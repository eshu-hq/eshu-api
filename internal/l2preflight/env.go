// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import "strings"

// presence says whether a container's environment defines a variable.
type presence int

const (
	absent presence = iota
	present
	// presenceUnknown: the render cannot decide, for example an optional
	// secret key or an envFrom source outside the render.
	presenceUnknown
)

// tri is a three-valued answer: yes, no, or the render cannot say.
type tri int

const (
	no tri = iota
	yes
	maybe
)

// binding is where one variable of one container comes from. value is
// read only for decisions inside the preflight (a flag's truthiness, a
// path, emptiness) and never reaches a Row. expands marks a literal holding
// a $(NAME) reference: value is then only its fixed text and valueKnown is
// false.
type binding struct {
	presence   presence
	source     string
	value      string
	valueKnown bool
	expands    bool
}

// set answers whether the variable is defined with a non-empty value. A
// secret-backed value counts as set: the render cannot see secret bytes. A
// literal with a reference is set only when its fixed text is not blank,
// since a reference may expand to nothing.
func (b binding) set() tri {
	switch {
	case b.presence == presenceUnknown:
		return maybe
	case b.presence == absent:
		return no
	case b.valueKnown && strings.TrimSpace(b.value) == "":
		return no
	case b.expands && strings.TrimSpace(b.value) == "":
		return maybe
	default:
		return yes
	}
}

// truthy answers whether the variable reads as on with the boot's flag
// rule: "1" or "true", trimmed and case-insensitive
// (api.AuthComputeEnabled, cmd/eshu-api localAuthEnabled).
func (b binding) truthy() tri {
	switch {
	case b.presence == absent:
		return no
	case b.presence == presenceUnknown || !b.valueKnown:
		return maybe
	}
	switch strings.ToLower(strings.TrimSpace(b.value)) {
	case "1", "true":
		return yes
	default:
		return no
	}
}

func optional(flag *bool) bool { return flag != nil && *flag }

// lookup resolves name in s's container with the kubelet's precedence: env
// entries beat envFrom, a later env entry beats an earlier one, and a later
// envFrom source beats an earlier one. An env entry the kubelet skips does
// not count, so an earlier entry or envFrom keeps the variable.
func (r *Render) lookup(s side, name string) binding {
	env := s.container.Env
	for i := len(env) - 1; i >= 0; i-- {
		if env[i].Name != name {
			continue
		}
		if b, ok := r.fromEnvVar(s, env[i]); ok {
			return b
		}
	}
	shadowed := false
	from := s.container.EnvFrom
	for i := len(from) - 1; i >= 0; i-- {
		src := from[i]
		if !strings.HasPrefix(name, src.Prefix) {
			continue
		}
		data, ok := r.envFromData(s, src)
		if !ok {
			shadowed = true
			continue
		}
		value, found := data[strings.TrimPrefix(name, src.Prefix)]
		if !found {
			continue
		}
		if shadowed {
			// An unresolved later source may override the value, but
			// the variable is defined either way.
			return binding{presence: present, source: SourceEnvFrom}
		}
		return binding{presence: present, source: SourceEnvFrom, value: value, valueKnown: true}
	}
	if shadowed {
		return binding{presence: presenceUnknown, source: SourceEnvFrom}
	}
	return binding{presence: absent, source: SourceAbsent}
}

// fromEnvVar binds one env entry. ok is false when the kubelet skips the
// entry without writing the variable.
func (r *Render) fromEnvVar(s side, e envVar) (b binding, ok bool) {
	vf := e.ValueFrom
	switch {
	case vf == nil:
		return literalBinding(e.Value), true
	case vf.SecretKeyRef != nil:
		if optional(vf.SecretKeyRef.Optional) {
			// The render cannot see whether the key exists, so it cannot
			// say whether the kubelet skips the entry.
			return binding{presence: presenceUnknown, source: SourceSecretKeyRef}, true
		}
		return binding{presence: present, source: SourceSecretKeyRef}, true
	case vf.ConfigMapKeyRef != nil:
		return r.fromConfigMapKey(s, vf.ConfigMapKeyRef)
	case len(vf.FieldRef) > 0:
		return binding{presence: present, source: SourceFieldRef}, true
	case len(vf.ResourceFieldRef) > 0:
		return binding{presence: present, source: SourceResourceFieldRef}, true
	default:
		return binding{presence: presenceUnknown, source: SourceValueFrom}, true
	}
}

func (r *Render) fromConfigMapKey(s side, ref *keyRef) (binding, bool) {
	data, ok := r.configMap(s.namespace, ref.Name)
	if !ok {
		// A ConfigMap the render does not show, or shows twice in the
		// namespace, leaves the value unseen whether or not the ref is
		// optional: the variable is undecided, never set. This mirrors
		// the envFrom posture for a ConfigMap outside the render.
		return binding{presence: presenceUnknown, source: SourceConfigMapKeyRef}, true
	}
	if value, found := data[ref.Key]; found {
		return binding{presence: present, source: SourceConfigMapKeyRef, value: value, valueKnown: true}, true
	}
	if optional(ref.Optional) {
		// The kubelet skips an optional key the ConfigMap lacks.
		return binding{}, false
	}
	// A required key the ConfigMap lacks stops the container from
	// starting; the render cannot say what the pod would see.
	return binding{presence: presenceUnknown, source: SourceConfigMapKeyRef}, true
}

// envFromData returns the variables an envFrom source contributes, before
// its prefix, and whether the render resolves the source. Only a ConfigMap
// present in the render resolves; a secretRef never does.
func (r *Render) envFromData(s side, src envFromSource) (map[string]string, bool) {
	if src.ConfigMapRef == nil {
		return nil, false
	}
	return r.configMap(s.namespace, src.ConfigMapRef.Name)
}

// unresolvedEnvFrom returns one reason per envFrom source of s that the
// render cannot resolve, in source order.
func (r *Render) unresolvedEnvFrom(s side) []string {
	var reasons []string
	for _, src := range s.container.EnvFrom {
		if _, ok := r.envFromData(s, src); ok {
			continue
		}
		switch {
		case src.SecretRef != nil:
			reasons = append(reasons, "secret_ref")
		case src.ConfigMapRef != nil:
			reasons = append(reasons, "config_map_not_in_render")
		default:
			reasons = append(reasons, "unrecognized_source")
		}
	}
	return reasons
}
