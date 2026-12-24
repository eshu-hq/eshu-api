// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package failureread

import (
	"context"
	"reflect"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

var (
	ctxType          = reflect.TypeFor[context.Context]()
	errType          = reflect.TypeFor[error]()
	localItemType    = reflect.TypeFor[apilibadmin.TerminalFailureListItem]()
	localAckItemType = reflect.TypeFor[apilibadmin.TerminalFailureAckRecord]()
)

// AdaptCoreReader wraps a structural collector-failure reader (such as
// coreserve.NewCollectorFailureReader) into eshu-api's local
// adminapi.TerminalFailureReadStore without requiring a direct import of
// github.com/eshu-hq/eshu/go/apilib/admin. It returns nil if raw is nil,
// a typed nil pointer, or does not expose compatible ListTerminalFailures
// and ListTerminalFailureAcks methods.
func AdaptCoreReader(raw any) apilibadmin.TerminalFailureReadStore {
	if raw == nil {
		return nil
	}
	if store, ok := raw.(apilibadmin.TerminalFailureReadStore); ok {
		rv := reflect.ValueOf(raw)
		if rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil
		}
		return store
	}
	rv := reflect.ValueOf(raw)
	if !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
		return nil
	}
	listM := rv.MethodByName("ListTerminalFailures")
	acksM := rv.MethodByName("ListTerminalFailureAcks")
	if !listM.IsValid() || !acksM.IsValid() {
		return nil
	}
	listT := listM.Type()
	acksT := acksM.Type()
	if listT.NumIn() != 2 || listT.NumOut() != 2 || listT.In(0) != ctxType || listT.Out(1) != errType {
		return nil
	}
	if acksT.NumIn() != 2 || acksT.NumOut() != 2 || acksT.In(0) != ctxType || acksT.Out(1) != errType {
		return nil
	}
	if !reflect.TypeFor[apilibadmin.TerminalFailureListFilter]().ConvertibleTo(listT.In(1)) {
		return nil
	}
	if !reflect.TypeFor[apilibadmin.TerminalFailureAckListFilter]().ConvertibleTo(acksT.In(1)) {
		return nil
	}
	outPageT := listT.Out(0)
	if outPageT.Kind() != reflect.Struct {
		return nil
	}
	itemsF, ok := outPageT.FieldByName("Items")
	if !ok || !itemsF.IsExported() || len(itemsF.Index) != 1 || itemsF.Type.Kind() != reflect.Slice || !itemsF.Type.Elem().ConvertibleTo(localItemType) {
		return nil
	}
	truncF, ok := outPageT.FieldByName("Truncated")
	if !ok || !truncF.IsExported() || len(truncF.Index) != 1 || truncF.Type.Kind() != reflect.Bool {
		return nil
	}
	cursorF, ok := outPageT.FieldByName("NextCursor")
	if !ok || !cursorF.IsExported() || len(cursorF.Index) != 1 || cursorF.Type.Kind() != reflect.String {
		return nil
	}
	if acksT.Out(0).Kind() != reflect.Slice || !acksT.Out(0).Elem().ConvertibleTo(localAckItemType) {
		return nil
	}
	return &coreReaderAdapter{
		listMethod:    listM,
		acksMethod:    acksM,
		filterType:    listT.In(1),
		ackFilterType: acksT.In(1),
	}
}

type coreReaderAdapter struct {
	listMethod    reflect.Value
	acksMethod    reflect.Value
	filterType    reflect.Type
	ackFilterType reflect.Type
}

func ctxValue(ctx context.Context) reflect.Value {
	if ctx == nil {
		return reflect.Zero(ctxType)
	}
	return reflect.ValueOf(ctx)
}

func (a *coreReaderAdapter) ListTerminalFailures(ctx context.Context, filter apilibadmin.TerminalFailureListFilter) (apilibadmin.TerminalFailureListPage, error) {
	out := a.listMethod.Call([]reflect.Value{
		ctxValue(ctx),
		reflect.ValueOf(filter).Convert(a.filterType),
	})
	if !out[1].IsNil() {
		return apilibadmin.TerminalFailureListPage{}, out[1].Interface().(error)
	}
	pageV := out[0]
	page := apilibadmin.TerminalFailureListPage{
		Truncated:  pageV.FieldByName("Truncated").Bool(),
		NextCursor: pageV.FieldByName("NextCursor").String(),
	}
	itemsV := pageV.FieldByName("Items")
	if n := itemsV.Len(); n > 0 {
		items := make([]apilibadmin.TerminalFailureListItem, n)
		for i := range n {
			items[i] = itemsV.Index(i).Convert(localItemType).Interface().(apilibadmin.TerminalFailureListItem)
		}
		page.Items = items
	}
	return page, nil
}

func (a *coreReaderAdapter) ListTerminalFailureAcks(ctx context.Context, filter apilibadmin.TerminalFailureAckListFilter) ([]apilibadmin.TerminalFailureAckRecord, error) {
	out := a.acksMethod.Call([]reflect.Value{
		ctxValue(ctx),
		reflect.ValueOf(filter).Convert(a.ackFilterType),
	})
	if !out[1].IsNil() {
		return nil, out[1].Interface().(error)
	}
	recsV := out[0]
	n := recsV.Len()
	if n == 0 {
		return nil, nil
	}
	recs := make([]apilibadmin.TerminalFailureAckRecord, n)
	for i := range n {
		recs[i] = recsV.Index(i).Convert(localAckItemType).Interface().(apilibadmin.TerminalFailureAckRecord)
	}
	return recs, nil
}
