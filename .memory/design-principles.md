# Design Principles — voice-to-note

**Priority: 1 (Foundation) | Type: Design Principles Ledger | Status: STUB — filled during onboarding context fill**

This repository's design principles, kept as a structured ledger: each entry records one decision and its intent from an architectural and engineering standpoint. It starts empty and grows from user input and code-review feedback; tooling never mines or invents an entry. Loaded per touched repository by @memory:design-principles (plan, build and review); a missing or sparse file is never an error.

<!-- STUB: agent fills during STEP 6 -->

## Purpose

STUB — filled during onboarding context fill

## Boundaries and Sensitive Zones

STUB — filled during onboarding context fill

| Zone | Surface (paths or area) | Why protected | Who approves a change |
|---|---|---|---|

## Key Links

STUB — filled during onboarding context fill

- [repository-context.md](repository-context.md): WHAT exists in this repository
- [../.engineeringrules/](../.engineeringrules/): HOW to code and test here (absent in a memory-only package)

## Ledger Entry Format

STUB — filled during onboarding context fill

One fenced `yaml` block per entry, under its category heading. Ids are
`DP-NNN`, sequential, never reused. `proposed` becomes `active` only with
the user's confirmation; an entry is superseded, never deleted. Every
change appends a Change Log row.

| Field | Required | Values |
|---|---|---|
| `id` | yes | `DP-NNN` |
| `category` | yes | `product-decision` · `system` · `architecture` · `devex` |
| `principle` | yes | one line, checkable by a reviewer |
| `intent` | yes | the why, from an architectural / engineering standpoint |
| `applies_to` | yes | paths or areas of this repository |
| `source` | yes | `user-input` · `code-review` · `incident` · `plan` |
| `status` | yes | `proposed` · `active` · `superseded` |
| `decided` | yes | `YYYY-MM-DD` |
| `supersedes` | no | `DP-NNN` |
| `evidence` | no | links: PR, review, issue |

<!-- EXAMPLE: the shape only. It is not an entry; never uncomment it.
```yaml
- id: DP-001
  category: architecture
  principle: "The core library never imports from the server package"
  intent: "Keeps the library usable standalone; a reverse import couples every consumer to the server's release cycle"
  applies_to: ["src/"]
  source: code-review
  status: proposed
  decided: 2026-01-01
  supersedes: null
  evidence: ["https://github.com/ORG/REPO/pull/0"]
```
-->

## Product Decision Principles

STUB — filled during onboarding context fill

_No entries yet._

## System Principles

STUB — filled during onboarding context fill

_No entries yet._

## Architecture Principles

STUB — filled during onboarding context fill

_No entries yet._

## DevEx Principles

STUB — filled during onboarding context fill

_No entries yet._

## Change Log

STUB — filled during onboarding context fill

| Date | ID | Change | By |
|---|---|---|---|

<!-- STUB: agent fills during STEP 6 -->
