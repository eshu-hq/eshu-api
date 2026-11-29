// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import (
	"encoding/json"
	"path"
	"reflect"
	"strings"
)

// contentVolumeKinds are the volume sources whose bytes the render pins by
// reference. Any other kind (emptyDir, hostPath, a claim, a CSI driver) is
// filled at run time, so equal specs prove nothing about equal files.
var contentVolumeKinds = map[string]bool{"secret": true, "configMap": true, "projected": true}

// checkScopedTokens (b): ESHU_SCOPED_TOKENS_FILE set or unset alike on both
// sides; when set, the same absolute path, served by the same volume source
// at the same place inside it. Both rows carry the one parity verdict.
func (r *Render) checkScopedTokens(c, d side) []Row {
	cb, db := r.lookup(c, envScopedTokens), r.lookup(d, envScopedTokens)
	result, reason := scopedParity(c, cb, d, db)
	return []Row{
		row(CheckScopedTokensFile, envScopedTokens, c, cb, result, reason),
		row(CheckScopedTokensFile, envScopedTokens, d, db, result, reason),
	}
}

func scopedParity(c side, cb binding, d side, db binding) (Result, string) {
	cs, ds := cb.set(), db.set()
	switch {
	case cs == maybe || ds == maybe:
		return Unknown, "presence_unknown"
	case cs == no && ds == no:
		return Pass, "both_unset"
	case cs != ds:
		return Fail, "set_on_one_side"
	case !cb.valueKnown || !db.valueKnown:
		return Unknown, "path_unknown"
	}
	cp, dp := path.Clean(strings.TrimSpace(cb.value)), path.Clean(strings.TrimSpace(db.value))
	switch {
	case cp != dp:
		return Fail, "path_differs"
	case !path.IsAbs(cp):
		return Unknown, "relative_path"
	case c.namespace != d.namespace:
		return Unknown, "namespaces_differ"
	}
	cv, reason := backingOf(c, cp)
	if reason != "" {
		return Unknown, reason
	}
	dv, reason := backingOf(d, dp)
	if reason != "" {
		return Unknown, reason
	}
	if !reflect.DeepEqual(cv, dv) {
		return Fail, "volume_source_differs"
	}
	return Pass, "same_path_same_source"
}

// backing is what serves a file path inside a container: the volume source
// (its pod-local name dropped), the mount's subPath, and the path below the
// mount point.
type backing struct {
	source  map[string]any
	subPath string
	rel     string
}

// backingOf finds the deepest mount covering abs in s and the volume behind
// it. A non-empty reason says why the render cannot pin the file.
func backingOf(s side, abs string) (backing, string) {
	best, bestLen, tie := -1, -1, false
	for i, m := range s.container.VolumeMounts {
		mp := path.Clean(m.MountPath)
		if !covers(mp, abs) {
			continue
		}
		switch {
		case len(mp) > bestLen:
			best, bestLen, tie = i, len(mp), false
		case len(mp) == bestLen:
			tie = true
		}
	}
	switch {
	case best < 0:
		return backing{}, "not_on_a_volume"
	case tie:
		return backing{}, "ambiguous_mount"
	}
	m := s.container.VolumeMounts[best]
	if m.SubPathExpr != "" {
		return backing{}, "subpath_expr"
	}
	src, ok := volumeSource(s.volumes, m.Name)
	if !ok {
		return backing{}, "volume_not_found"
	}
	if len(src) != 1 {
		return backing{}, "volume_kind_unverifiable"
	}
	for kind := range src {
		if !contentVolumeKinds[kind] {
			return backing{}, "volume_kind_unverifiable"
		}
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(abs, path.Clean(m.MountPath)), "/")
	return backing{source: src, subPath: m.SubPath, rel: rel}, ""
}

func covers(mountPath, abs string) bool {
	return mountPath == "/" || abs == mountPath || strings.HasPrefix(abs, mountPath+"/")
}

// volumeSource returns the named pod volume without its name field.
func volumeSource(volumes []json.RawMessage, name string) (map[string]any, bool) {
	for _, raw := range volumes {
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			continue
		}
		if n, _ := v["name"].(string); n != name {
			continue
		}
		delete(v, "name")
		return v, true
	}
	return nil, false
}
