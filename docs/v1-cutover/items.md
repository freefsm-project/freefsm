# Item company scope — #111

**Keep shared selection; block contraction pending ownership review.** A SQL
NULL is reachable after upgrade. It is distinct from a recorded zero, an
unmatched ID or another company's ID.

* `021_company_id_multitenant` adds nullable ownership. At
  `042_normalized_invoice_settlement`, `internal/database/database.go`
  (`materializeLegacyTenancy`) includes Items in the locked tenant inventory:
  create a company if absent, backfill a sole company, reject ambiguous NULLs.
  `051_customer_company_backfill` repeats the sole-company mapping and
  multi-company rejection. Neither batch runs again on an already upgraded DB.
* `TestItemUpgradePreservesIdentitiesSnapshotsAndRejectsInvalidLegacy` inserts
  archived Item 4301 **after 051**, before 058, without a company. After tax
  correction the full migration tree preserves every original Item column,
  including NULL, and the Job snapshot. `058_item_facets` validates facets
  and reserves SKUs, not ownership. Current `authorization/item.go` creation
  and `database/seed.go` supply a company.
* `docs/v1-integration-20-46.md` and
  `TestIntegrationDocumentTransactionCreationHTTP` explicitly support shared
  NULL Item selection for Estimates and Invoices. This is evidence against a
  blanket denial. It does not establish who owns every residual row.

The current browser boundary, maintenance/archive, selection, field lookup
and sync (`authorization/item*.go`) accept matching company or NULL.
`exports/items.go` applies that predicate at snapshot and download recheck
for base, Pricebook and Cost. Field lookup/sync excludes Cost. Item Activity
now distinguishes SQL NULL from zero (`TestItemActivityDistinguishesSharedFromExplicitZeroCompany`).

### Phase 2 source review (`5ac2da6` plus working edits)

`handlers/items.go` sends edits to `authorization/item.go`. At the baseline,
`SaveItem` checked eligibility without locking, then updated by ID alone.
An independent writer changing NULL to another company outside advisory
lock 190019 could commit while the update waited. The edit could then
modify the other company's row. The working edit reads the eligible audit
before-image `FOR UPDATE`, including `deleted_at IS NULL` for edits.
`SetItemArchived` also locks its scoped before-image for archive/restore.
Neither operation assigns ownership. `TestItemEditRechecksSharedOwnershipAfterRowWait`
in `internal/handlers/item_permissions_integration_test.go` exercises a shared
edit, a concurrent ownership change and expected HTTP 404 with the prior
name preserved.

`authorization/item_selection.go` already checks new selections under
`FOR SHARE`; `item_catalog.go` uses the same company-or-NULL condition for
active, unarchived field lookup and sync. Existing commercial captures
remain independent of the current Item. No selection predicate changed.

### Outstanding review

Before contracting, inventory all unresolved IDs, including archived rows:

```sql
SELECT i.id, i.company_id, i.is_active, i.deleted_at
FROM items i LEFT JOIN companies c ON c.id = i.company_id
WHERE c.id IS NULL OR i.company_id <= 0
ORDER BY i.id;
```

For each result require source evidence and review of shared versus owned
access, including maintenance and sensitive exports across companies.
Do not infer ownership from a line reference, current editor or today's
company count. No new ownership mapping or automatic preflight is installed.
