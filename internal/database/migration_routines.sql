-- Existing routines replaced by pending migrations. Creation of an absent
-- routine needs schema CREATE, while replacing one needs effective ownership.
-- Signatures distinguish overloads; an unrelated routine is not an obstacle.
WITH replacements(migration, signature) AS (VALUES
 ('044_category_status_workflows','guard_settled_invoice_update()'),
 ('058_typed_custom_fields','validate_custom_field_conversion_pair()'),
 ('058_workflow_replacement','guard_estimate_conversion_tombstone()'),
 ('068_integration_identity_master_guards','guard_estimate_conversion_tombstone()'),
 ('068_integration_identity_master_guards','guard_invoice_conversion_tombstone()'),
 ('068_integration_identity_master_guards','master_work_selection()'),
 ('073_retained_global_fields','conversion_field_snapshot(uuid)'),
 ('073_retained_global_fields','validate_custom_field_conversion_pair()'),
 ('075_job_title_whitespace','job_title_is_blank(text)'),
 ('076_asset_associations','asset_identity_guard()'),
 ('077_asset_association_repairs','job_asset_link_mirror()'),
 ('077_commercial_anchors','job_planning_invariants()'),
 ('097_delivery_dispatch_fence','guard_document_delivery_update()'),
 ('097_delivery_dispatch_fence','validate_document_delivery_reference()'),
 ('103_master_lease_dependencies','job_contact_archive_guard()'),
 ('104_lease_placement_timeline','lease_dependency_guard()'),
 ('104_lease_placement_timeline','set_lease_master_dependencies(bigint,bigint,bigint,bigint,text,boolean,jsonb)'),
 ('106_draft_lease_details','lease_registration_dependency_check()'),
 ('108_lease_collaboration','validate_tag_link_target_ownership()'),
 ('108_lease_collaboration','validate_file_target_ownership()'),
 ('109_draft_lease_lifecycle','lease_dependency_validate(bigint)'),
 ('111_lease_finalized_selection_guard','lease_finalized_draft_guard()'),
 ('112_retained_lease_placement_timeline','lease_asset_timeline_validate(bigint)'),
 ('121_lease_notice_history','lease_event_coverage_validate()'),
 ('121_lease_notice_history','lease_customer_blocks_archive(bigint)'),
 ('121_lease_notice_history','lease_premises_blocks_archive(bigint)'),
 ('121_lease_notice_history','lease_asset_blocks_archive(bigint)'),
 ('121_lease_notice_history','lease_registration_dependency_check()'),
 ('121_lease_notice_history','lease_finalized_draft_guard()'),
 ('122_lease_fact_corrections','lease_finalized_draft_guard()')
)
SELECT migration, signature FROM replacements
JOIN pg_proc p ON p.oid = to_regprocedure(format('%I.%s', current_schema(), signature))
WHERE NOT pg_has_role(p.proowner,'USAGE')
  AND NOT EXISTS(SELECT FROM schema_migrations WHERE name=migration)
ORDER BY migration,signature LIMIT 1;
