# Invoice Asset consumer ledger (#111)

`jobs.asset_id` remains a compatibility selection, not evidence of an
operational relationship. Migration 076 preserves legacy links, including
non-authorizing historical references; 077's mirror can select an existing
link without removing other explicit links. `ChangeJobAsset` can add a link
without populating the slot. Consequently a blank slot does not mean that
the Job has no Assets.

**Defect reproduced:** after an Asset company mismatch with the same
Customer ID, a previously reviewed generation returned 200 and published a
second version. `authorization/invoice_assets.go` now joins the selected
Asset to an operational, not-unlinked canonical link, checks company across
Invoice, Job and Asset and Customer across all three and the link, and excludes
archived Assets. Missing eligibility omits the optional Asset; it does not
discard the document's existing Job relationship (including the ARC-03
archived Job exception). `TestInvoiceAssetSourceDriftHTTP` exercises company
drift, historical and unlinked rows and Asset archive through authenticated
HTTP: stale intent returns 409, fresh review and detail omit the Asset, and
confirmed stale download returns the original bytes.

| Consumer | Evidence and boundary |
| --- | --- |
| Invoice detail (`handlers/invoices.go`, `templates/invoices_show.templ`) | One navigable Asset, using the recorded link number and name. Job visibility and All Records Asset View are required for navigation. `LinkedJobAssets` also serves Job history; historical labels are not navigation authority. |
| Browser and field PDF review, generation and staleness (`authorization/pdf_versions.go`, `pdf_operations.go`, `api/v1/pdf.go`) | Invoice source format 2 captures one optional Asset's ID, manufacturer, model and serial. Estimate source has no Asset. `services.RenderPDFSource` renders captured values. New review and generation compare the source and review clocks; version staleness uses rendering equivalence, not the review clock. |
| Capture and concurrency | `Service.transaction` takes advisory lock 190019, shared by the statement-level `job_asset_link_write_lock` through `master_write_lock` (058/076). `savePDFVersion` locks document, Customer, Job and selected Asset rows and rechecks access and source before insert and audit. The fence covers link updates **and inserts**; a row lock alone would miss a newly inserted link. An earlier review isn't a reservation. |
| History and Delivery | `document_pdf_versions` retains exact source and bytes. Stale confirmation selects that version; `pdf_delivery.go` checks the selection. ADR 0004 requires immutable Delivery content and attachment on retry. No rewrite, regeneration or inferred historical selection during migration, backup or recovery. |

### Phase 2 source review (`5ac2da6` plus working edits)

`InvoiceHandler.Show` calls `authorization.Service.InvoiceAsset` for a
visible Job. That reader and `pdfSource` share `invoiceAssetJoin`; neither
selects by link order. `authorization/job_assets.go` (`ChangeJobAsset`)
can leave a distinct operational link when the selected one is unlinked.
The new `selection-cleared` case in
`internal/handlers/pdf_invoice_asset_test.go` adds a second link through
HTTP, removes the selected one and checks the blank slot and remaining link.
It expects no substitution in detail or field PDF source, rejection of the
old generation intent and identical confirmed historical bytes.
No production selection change was needed.

**Contraction blocked.** Removing the slot or changing the singular output
requires a reviewed selection contract and evidence for all remaining Job
writers/readers. This slice establishes neither all/subset/primary semantics
nor a mapping from link order. It does not certify other Job consumers,
historical fixture upgrades, worker replay or backup/restore.
