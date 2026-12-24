// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// nvdBaselineTripCloseRoute is the native-dispatch route of the
// nvd-baseline-trip-close lane (core eshu#11135/#13131, coreserve
// v0.9.26): the operator close for an open durable NVD baseline trip
// latch. It registers explicitly inside RequireAuth, ahead of the
// generic /api/ proxy, behind AdminMutationNVDBaselineTripClose and
// the local admin mutation lane, mounted via
// coreserve.MountAdminNVDBaselineTripClose over PG-only
// AdminMutationDeps.
const nvdBaselineTripCloseRoute = "POST /api/v0/admin/nvd-baseline-trip/close"
