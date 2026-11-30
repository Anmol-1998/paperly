# ADR 0005: Staff-operated product onboarding

- Status: requirement accepted; detailed design deferred to Phase 1
- Date: 2026-08-22

## Context

New products must be added by sales or catalogue staff without developer help, direct SQL, or configuration changes. Product onboarding spans catalogue data, category attributes, purchasable SKUs, prices, inventory, images, and publication state.

## Working decision

Provide a guided administration workflow with draft, validation, preview, and publish stages. Staff select a category and its allowed attributes, enter product-level information, select variant values, and generate candidate SKU combinations. Staff can remove invalid combinations and must review SKU codes, prices, and stock before publishing.

Publishing must be an explicit authorized operation. Incomplete or invalid drafts remain invisible to customers. Important changes and the responsible staff identity are audited.

## Deferred automation

Bulk CSV import will be considered after the interactive workflow validates the data model. AI may draft descriptions only after the MVP and must require staff review. External catalogue ingestion and automatic publication are out of scope.

## Falsification probe

Ask a non-developer to add a fountain pen with colour and nib variants, a notebook with size and ruling variants, and a refill compatible with selected products. Reject the workflow if it requires SQL, creates duplicate SKU combinations, permits incomplete publication, or makes correction and audit history unclear.
