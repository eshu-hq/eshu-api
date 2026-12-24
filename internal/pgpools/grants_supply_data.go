// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import coreserve "github.com/eshu-hq/eshu/go/coreserve"

// supplyWriteGrantsData is the supply-chain suppression census folded into AdminWrite.
var supplyWriteGrantsData = []coreserve.AdminMutationGrant{
	schemaGrant("public"),
	tableGrant("public", "fact_records", privInsert, "collector_kind,domain_family,fact_id,fact_kind,fencing_token,generation_id,ingested_at,is_tombstone,observed_at,payload,schema_version,scope_id,source_confidence,source_fact_key,source_record_id,source_system,source_uri,stable_fact_key"),
	tableGrant("public", "fact_records", privSelect, "collector_kind,domain_family,fact_id,fact_kind,fencing_token,generation_id,ingested_at,is_tombstone,observed_at,payload,schema_version,scope_id,source_confidence,source_fact_key,source_record_id,source_system,source_uri,stable_fact_key"),
	tableGrant("public", "fact_records", privUpdate, "collector_kind,fact_kind,fencing_token,ingested_at,is_tombstone,observed_at,payload,schema_version,source_confidence,source_fact_key,source_record_id,source_system,source_uri,stable_fact_key"),
	tableGrant("public", "fact_work_items", privInsert, "attempt_count,claim_until,created_at,domain,failure_class,failure_details,failure_message,generation_id,last_attempt_at,lease_owner,next_attempt_at,payload,scope_id,stage,status,updated_at,visible_at,work_item_id"),
	tableGrant("public", "fact_work_items", privSelect, "work_item_id"),
	tableGrant("public", "ingestion_scopes", privInsert, "active_generation_id,collector_kind,ingested_at,observed_at,parent_scope_id,partition_key,payload,scope_id,scope_kind,source_key,source_system,status"),
	tableGrant("public", "ingestion_scopes", privSelect, "active_generation_id,scope_id,status"),
	tableGrant("public", "ingestion_scopes", privUpdate, "ingested_at,observed_at,status"),
	tableGrant("public", "projector_scope_claim_fences", privInsert, "fence,scope_id"),
	tableGrant("public", "projector_scope_claim_fences", privSelect, "scope_id"),
	tableGrant("public", "scope_generations", privInsert, "activated_at,freshness_hint,generation_id,ingested_at,is_delta,observed_at,payload,scope_id,source_commit_sha,status,superseded_at,trigger_kind"),
	tableGrant("public", "scope_generations", privSelect, "generation_id,ingested_at,scope_id,status"),
}
