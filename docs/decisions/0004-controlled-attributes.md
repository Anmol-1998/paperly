# ADR 0004: Controlled category attributes

- Status: hypothesis for Phase 1 design
- Date: 2026-08-22

## Context

Administrators need to add products across categories without adding a database column for every attribute. Uncontrolled EAV makes validation, filtering, uniqueness, and querying difficult.

## Working hypothesis

Categories define an approved set of typed attribute definitions. Products and SKUs store validated values against those definitions, and SKU combinations must be uniquely identifiable. The exact relational representation remains undecided until Phase 1 modelling.

## Falsification probe

Model and query representative pens, notebooks, pencils, markers, refills, art supplies, and desk accessories. Reject the design if it cannot enforce types and allowed values, efficiently filter common attributes, or prevent duplicate SKU combinations.
