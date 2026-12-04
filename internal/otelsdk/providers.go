// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Resource identity. core-api runs as eshu-core-api, so the two
// services never share a service_name series.
const (
	ServiceName      = "eshu-api"
	ServiceNamespace = "eshu"
	// MeterScope is the instrumentation scope of this package's own
	// series (the gather-error counter, the pool gauges, and the
	// connect-failure counter).
	MeterScope = "eshu-api/otelsdk"
	// GatherErrorsMetric counts families a /metrics scrape could not
	// gather; the failing family is named in the ERROR log line.
	GatherErrorsMetric = "eshu_api_metrics_gather_errors_total"
)

// Standard OTLP environment the trace exporter decision reads.
const (
	EndpointEnv       = "OTEL_EXPORTER_OTLP_ENDPOINT"
	TracesEndpointEnv = "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"
	ProtocolEnv       = "OTEL_EXPORTER_OTLP_PROTOCOL"
	TracesProtocolEnv = "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"
)

// gatherErrorLogLimit bounds the logged gather error text. The text
// names metrics and closed label values, but a registry with many
// broken series must not write an unbounded line.
const gatherErrorLogLimit = 2048

// resourceLabelKeys are the resource attributes copied onto every
// series as constant labels: the single source for the exporter's
// allow filter and the deny view, so the two cannot drift.
var resourceLabelKeys = []attribute.Key{"service.name", "service.namespace"}

// Config carries New's inputs. Every field is optional.
type Config struct {
	// Getenv reads the endpoint and protocol variables; nil reads an
	// empty environment. The OTLP exporter itself reads the process
	// environment for the rest of OTEL_EXPORTER_*.
	Getenv func(string) string
	// Logger receives the gather-error line; nil discards it.
	Logger *slog.Logger
	// SpanExporter, when set, replaces the env-configured OTLP
	// exporter (tests use an in-memory one).
	SpanExporter sdktrace.SpanExporter
}

// Providers is the built meter and tracer pair plus the registry the
// /metrics tail renders.
type Providers struct {
	meter        *sdkmetric.MeterProvider
	tracer       *sdktrace.TracerProvider
	registry     *prometheus.Registry
	gatherErrors metric.Int64Counter
	pools        *dbStats
	connects     *connectFailures
	log          *slog.Logger

	shutdownOnce sync.Once
	shutdownErr  error
}

// New builds the providers. It never dials: the OTLP gRPC client
// connects lazily, so a dead collector cannot block the boot.
func New(ctx context.Context, cfg Config) (*Providers, error) {
	getenv := cfg.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	wantOTLP := strings.TrimSpace(getenv(EndpointEnv)) != "" || strings.TrimSpace(getenv(TracesEndpointEnv)) != ""
	if wantOTLP {
		if err := checkProtocol(getenv); err != nil {
			return nil, err
		}
	}
	res := resource.NewSchemaless(
		attribute.String("service.name", ServiceName),
		attribute.String("service.namespace", ServiceNamespace),
	)
	registry := prometheus.NewRegistry()
	exporter, err := otelprom.New(
		otelprom.WithRegisterer(registry),
		otelprom.WithResourceAsConstantLabels(attribute.NewAllowKeysFilter(resourceLabelKeys...)),
	)
	if err != nil {
		return nil, fmt.Errorf("otelsdk: prometheus exporter: %w", err)
	}
	meter := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(exporter),
		sdkmetric.WithView(reservedAttributeView()),
	)
	p := &Providers{meter: meter, registry: registry, log: log}
	if err := p.registerOwnInstruments(); err != nil {
		_ = meter.Shutdown(ctx)
		return nil, err
	}
	spans := cfg.SpanExporter
	if spans == nil && wantOTLP {
		spans, err = otlptracegrpc.New(ctx)
		if err != nil {
			_ = meter.Shutdown(ctx)
			return nil, fmt.Errorf("otelsdk: OTLP trace exporter: %w", err)
		}
	}
	if spans != nil {
		// A panic value can echo request values, and library spans use
		// this provider, so span.End must not record it.
		p.tracer = sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(spans),
			sdktrace.WithoutPanicRecording())
	}
	return p, nil
}

// checkProtocol refuses a non-grpc protocol. The signal-specific
// variable overrides the generic one, as the OTLP spec orders them.
func checkProtocol(getenv func(string) string) error {
	name, value := TracesProtocolEnv, strings.TrimSpace(getenv(TracesProtocolEnv))
	if value == "" {
		name, value = ProtocolEnv, strings.TrimSpace(getenv(ProtocolEnv))
	}
	if value != "" && value != "grpc" {
		return fmt.Errorf("otelsdk: %s=%q is not supported: the trace exporter speaks OTLP grpc only (set grpc or unset it)", name, value)
	}
	return nil
}

// registerOwnInstruments registers the gather-error counter, with its
// zero baseline exported now so the first failure is an increase(),
// the pool instruments, and the connect-failure counter.
func (p *Providers) registerOwnInstruments() error {
	meter := p.meter.Meter(MeterScope)
	counter, err := meter.Int64Counter(GatherErrorsMetric,
		metric.WithDescription("Families the GET /metrics OTEL tail could not gather; the ERROR log line names them."))
	if err != nil {
		return fmt.Errorf("otelsdk: register %s: %w", GatherErrorsMetric, err)
	}
	counter.Add(context.Background(), 0)
	p.gatherErrors = counter
	pools, err := newDBStats(meter)
	if err != nil {
		return err
	}
	p.pools = pools
	connects, err := newConnectFailures(meter)
	if err != nil {
		return err
	}
	p.connects = connects
	return nil
}

// reservedAttributeView drops point-level copies of the resource label
// keys (dotted and underscore spellings). client_golang rejects a series
// whose variable label repeats a constant label, which would fail the
// whole family; the resource already carries the value.
func reservedAttributeView() sdkmetric.View {
	keys := make([]attribute.Key, 0, 2*len(resourceLabelKeys))
	for _, key := range resourceLabelKeys {
		keys = append(keys, key, attribute.Key(strings.ReplaceAll(string(key), ".", "_")))
	}
	return sdkmetric.NewView(
		sdkmetric.Instrument{Name: "*"},
		sdkmetric.Stream{AttributeFilter: attribute.NewDenyKeysFilter(keys...)},
	)
}

// MeterProvider is the SDK meter provider coreserve.NewInstruments
// registers the eshu_dp_* instruments on.
func (p *Providers) MeterProvider() *sdkmetric.MeterProvider { return p.meter }

// TracerProvider is the SDK tracer provider, or nil when no exporter
// is configured (the otel global then stays the no-op provider).
func (p *Providers) TracerProvider() *sdktrace.TracerProvider { return p.tracer }

// RegisterDBStats publishes db's database/sql statistics under the
// label pool="<pool>". pool must match ^[a-z][a-z0-9_]*$ and be new;
// db must be non-nil. A closed db keeps reporting its final counts.
func (p *Providers) RegisterDBStats(pool string, db *sql.DB) error {
	return p.pools.register(pool, db)
}

// WriteMetrics gathers the registry and writes it to w in Prometheus
// text format (0.0.4) with one Write. A gather error drops only the
// failing families: the rest are still written, the error is logged
// at ERROR, and the gather-error counter moves by the failure count.
func (p *Providers) WriteMetrics(w io.Writer) {
	families, err := p.registry.Gather()
	if err != nil {
		p.reportGatherError(err)
	}
	var out, one bytes.Buffer
	format := expfmt.NewFormat(expfmt.TypeTextPlain)
	for _, family := range families {
		one.Reset()
		if encErr := expfmt.NewEncoder(&one, format).Encode(family); encErr != nil {
			p.reportGatherError(fmt.Errorf("encode %s: %w", family.GetName(), encErr))
			continue
		}
		out.Write(one.Bytes())
	}
	if out.Len() > 0 {
		_, _ = w.Write(out.Bytes())
	}
}

func (p *Providers) reportGatherError(err error) {
	count := int64(1)
	var multi prometheus.MultiError
	if errors.As(err, &multi) && len(multi) > 0 {
		count = int64(len(multi))
	}
	p.gatherErrors.Add(context.Background(), count)
	text := truncateGatherError(err.Error(), gatherErrorLogLimit)
	p.log.Error("eshu-api metrics scrape dropped OTEL families that failed to gather",
		"error_count", count,
		"error", text,
	)
}

// truncateGatherError cuts text to at most limit bytes. The cut moves
// back to a rune boundary so the log line is never invalid UTF-8.
func truncateGatherError(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "...(truncated)"
}

// Shutdown flushes queued spans, then stops the tracer and meter
// providers, all within ctx. It is safe to call more than once; later
// calls return the first result.
func (p *Providers) Shutdown(ctx context.Context) error {
	p.shutdownOnce.Do(func() {
		var errs []error
		if p.tracer != nil {
			if err := p.tracer.Shutdown(ctx); err != nil {
				errs = append(errs, fmt.Errorf("otelsdk: tracer provider shutdown: %w", err))
			}
		}
		if err := p.meter.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("otelsdk: meter provider shutdown: %w", err))
		}
		p.shutdownErr = errors.Join(errs...)
	})
	return p.shutdownErr
}
