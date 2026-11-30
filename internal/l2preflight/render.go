// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Lookup and input errors. No message names the object asked for or quotes
// the input: the error text is as safe to paste as the report.
var (
	// ErrNotFound: no object in the render matches a target, or the
	// workload has no container of the target name.
	ErrNotFound = errors.New("l2preflight: not found in the render")
	// ErrAmbiguous: more than one workload matches a target; set the
	// target's namespace to narrow it.
	ErrAmbiguous = errors.New("l2preflight: more than one object in the render matches")
	// ErrEmpty: the input holds no object at all.
	ErrEmpty = errors.New("l2preflight: the render holds no objects")
)

// Target names one workload by kind and name (namespace optional) and the
// container inside its pod template whose environment the preflight reads.
type Target struct {
	Kind, Name, Namespace, Container string
}

// object is the subset of a rendered Kubernetes object the preflight reads.
type object struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name      string            `json:"name"`
		Namespace string            `json:"namespace"`
		Labels    map[string]string `json:"labels"`
	} `json:"metadata"`
	Items []json.RawMessage `json:"items"`
	Data  map[string]string `json:"data"`
	Spec  json.RawMessage   `json:"spec"`
}

// configMapEntry is one ConfigMap of the render. A name that appears twice in
// one namespace is ambiguous and never resolves.
type configMapEntry struct {
	data      map[string]string
	ambiguous bool
}

// Render is a parsed rendered-manifest set: the workloads in input order and
// the ConfigMaps keyed by namespace and name.
type Render struct {
	objects    []object
	configMaps map[string]*configMapEntry
}

func configMapKeyOf(namespace, name string) string { return namespace + "/" + name }

// ParseRender reads rendered objects as JSON: one or more concatenated
// documents (the `yq -o=json` stream form), each a single object or a
// List-kind object with items (the `kubectl ... -o json` form), nested Lists
// included. A null document is skipped.
func ParseRender(r io.Reader) (*Render, error) {
	render := &Render{configMaps: map[string]*configMapEntry{}}
	dec := json.NewDecoder(r)
	for {
		var doc json.RawMessage
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, safeJSONError(err)
		}
		if err := render.add(doc); err != nil {
			return nil, err
		}
	}
	if len(render.objects) == 0 && len(render.configMaps) == 0 {
		return nil, ErrEmpty
	}
	return render, nil
}

func (r *Render) add(doc json.RawMessage) error {
	if bytes.Equal(bytes.TrimSpace(doc), []byte("null")) {
		return nil
	}
	var obj object
	if err := json.Unmarshal(doc, &obj); err != nil {
		return safeJSONError(err)
	}
	if obj.Items != nil || strings.HasSuffix(obj.Kind, "List") {
		for _, item := range obj.Items {
			if err := r.add(item); err != nil {
				return err
			}
		}
		return nil
	}
	if obj.Kind == "ConfigMap" {
		key := configMapKeyOf(obj.Metadata.Namespace, obj.Metadata.Name)
		if prior, ok := r.configMaps[key]; ok {
			prior.ambiguous = true
			return nil
		}
		r.configMaps[key] = &configMapEntry{data: obj.Data}
		return nil
	}
	// A Secret's data is never read; drop it rather than hold it.
	obj.Data = nil
	r.objects = append(r.objects, obj)
	return nil
}

// safeJSONError reports where a decode failed without quoting the input:
// encoding/json's syntax error text can carry an input character.
func safeJSONError(err error) error {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fmt.Errorf("l2preflight: render is not valid JSON near byte %d", syntax.Offset)
	}
	var typed *json.UnmarshalTypeError
	if errors.As(err, &typed) {
		return fmt.Errorf("l2preflight: render has an unexpected JSON type near byte %d", typed.Offset)
	}
	return errors.New("l2preflight: render could not be decoded")
}

// configMap returns the data of the ConfigMap name in namespace and whether
// the render resolves it unambiguously.
func (r *Render) configMap(namespace, name string) (map[string]string, bool) {
	entry, ok := r.configMaps[configMapKeyOf(namespace, name)]
	if !ok || entry.ambiguous {
		return nil, false
	}
	return entry.data, true
}

// podSpec, container and their parts mirror the Kubernetes pod-template
// fields the preflight reads.
type podSpec struct {
	Containers []container       `json:"containers"`
	Volumes    []json.RawMessage `json:"volumes"`
}

type container struct {
	Name         string          `json:"name"`
	Env          []envVar        `json:"env"`
	EnvFrom      []envFromSource `json:"envFrom"`
	VolumeMounts []volumeMount   `json:"volumeMounts"`
}

type envVar struct {
	Name      string        `json:"name"`
	Value     string        `json:"value"`
	ValueFrom *envVarSource `json:"valueFrom"`
}

type envVarSource struct {
	SecretKeyRef     *keyRef         `json:"secretKeyRef"`
	ConfigMapKeyRef  *keyRef         `json:"configMapKeyRef"`
	FieldRef         json.RawMessage `json:"fieldRef"`
	ResourceFieldRef json.RawMessage `json:"resourceFieldRef"`
}

type keyRef struct {
	Name     string `json:"name"`
	Key      string `json:"key"`
	Optional *bool  `json:"optional"`
}

type envFromSource struct {
	Prefix       string     `json:"prefix"`
	ConfigMapRef *sourceRef `json:"configMapRef"`
	SecretRef    *sourceRef `json:"secretRef"`
}

type sourceRef struct {
	Name string `json:"name"`
}

type volumeMount struct {
	Name        string `json:"name"`
	MountPath   string `json:"mountPath"`
	SubPath     string `json:"subPath"`
	SubPathExpr string `json:"subPathExpr"`
}

// side is one resolved target: the container, the pod it runs in, and the
// pod-template labels a NetworkPolicy selector matches against. labelsKnown
// is false when the render carries no template metadata, so a selector the
// preflight cannot evaluate is UNKNOWN rather than a non-match.
type side struct {
	label       string
	namespace   string
	container   container
	volumes     []json.RawMessage
	labels      map[string]string
	labelsKnown bool
}

// resolve finds target's workload and container. The pod template sits at
// spec for a Pod, spec.jobTemplate.spec.template.spec for a CronJob, and
// spec.template.spec for every other kind (Deployment, StatefulSet,
// DaemonSet, ReplicaSet, Job, and template-shaped custom kinds).
func (r *Render) resolve(label string, target Target) (side, error) {
	var match *object
	for i := range r.objects {
		obj := &r.objects[i]
		if !strings.EqualFold(obj.Kind, target.Kind) || obj.Metadata.Name != target.Name {
			continue
		}
		if target.Namespace != "" && obj.Metadata.Namespace != target.Namespace {
			continue
		}
		if match != nil {
			return side{}, fmt.Errorf("%s workload: %w", label, ErrAmbiguous)
		}
		match = obj
	}
	if match == nil {
		return side{}, fmt.Errorf("%s workload: %w", label, ErrNotFound)
	}
	pod, err := podTemplate(match)
	if err != nil {
		return side{}, fmt.Errorf("%s workload: %w", label, err)
	}
	labels, known := templateLabels(match)
	for _, c := range pod.Containers {
		if c.Name == target.Container {
			return side{label: label, namespace: match.Metadata.Namespace, container: c, volumes: pod.Volumes, labels: labels, labelsKnown: known}, nil
		}
	}
	return side{}, fmt.Errorf("%s container: %w", label, ErrNotFound)
}

func podTemplate(obj *object) (podSpec, error) {
	var pod podSpec
	if len(obj.Spec) == 0 {
		return pod, nil
	}
	var err error
	switch {
	case strings.EqualFold(obj.Kind, "Pod"):
		err = json.Unmarshal(obj.Spec, &pod)
	case strings.EqualFold(obj.Kind, "CronJob"):
		var spec struct {
			JobTemplate struct {
				Spec struct {
					Template struct {
						Spec podSpec `json:"spec"`
					} `json:"template"`
				} `json:"spec"`
			} `json:"jobTemplate"`
		}
		err = json.Unmarshal(obj.Spec, &spec)
		pod = spec.JobTemplate.Spec.Template.Spec
	default:
		var spec struct {
			Template struct {
				Spec podSpec `json:"spec"`
			} `json:"template"`
		}
		err = json.Unmarshal(obj.Spec, &spec)
		pod = spec.Template.Spec
	}
	if err != nil {
		return podSpec{}, safeJSONError(err)
	}
	return pod, nil
}

// templateMeta is the pod-template metadata the preflight reads: only the
// labels a NetworkPolicy podSelector matches against.
type templateMeta struct {
	Metadata *struct {
		Labels map[string]string `json:"labels"`
	} `json:"metadata"`
}

// templateLabels returns the pod-template labels of obj and whether the
// render carries template metadata at all. A Pod's labels live beside its
// spec; a CronJob nests them under jobTemplate; every other kind nests them
// under spec.template. Absent metadata is unknown, never empty: callers must
// not read it as a non-match.
func templateLabels(obj *object) (map[string]string, bool) {
	if strings.EqualFold(obj.Kind, "Pod") {
		if obj.Metadata.Labels == nil {
			return nil, false
		}
		return obj.Metadata.Labels, true
	}
	var meta templateMeta
	var raw json.RawMessage
	switch {
	case strings.EqualFold(obj.Kind, "CronJob"):
		var spec struct {
			JobTemplate struct {
				Spec struct {
					Template json.RawMessage `json:"template"`
				} `json:"spec"`
			} `json:"jobTemplate"`
		}
		if err := json.Unmarshal(obj.Spec, &spec); err != nil {
			return nil, false
		}
		raw = spec.JobTemplate.Spec.Template
	default:
		var spec struct {
			Template json.RawMessage `json:"template"`
		}
		if err := json.Unmarshal(obj.Spec, &spec); err != nil {
			return nil, false
		}
		raw = spec.Template
	}
	if len(raw) == 0 {
		return nil, false
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, false
	}
	if meta.Metadata == nil {
		return nil, false
	}
	return meta.Metadata.Labels, true
}
