// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// AdminProviderConfigMutations routes served locally through the G6b/G6d
// auth lanes.
const (
	providerConfigCreateRoute         = "POST /api/v0/auth/admin/provider-configs"
	providerConfigUpdateRoute         = "POST /api/v0/auth/admin/provider-configs/{provider_config_id}"
	providerConfigRevertRoute         = "POST /api/v0/auth/admin/provider-configs/{provider_config_id}/revert"
	providerConfigEnableRoute         = "POST /api/v0/auth/admin/provider-configs/{provider_config_id}/enable"
	providerConfigDisableRoute        = "POST /api/v0/auth/admin/provider-configs/{provider_config_id}/disable"
	providerConfigTestConnectionRoute = "POST /api/v0/auth/admin/provider-configs/{provider_config_id}/test-connection"
)

// providerConfigRoutes lists every route of the
// AdminProviderConfigMutations family in registration order.
var providerConfigRoutes = []string{
	providerConfigCreateRoute,
	providerConfigUpdateRoute,
	providerConfigRevertRoute,
	providerConfigEnableRoute,
	providerConfigDisableRoute,
	providerConfigTestConnectionRoute,
}
