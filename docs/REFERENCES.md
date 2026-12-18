# Reference data and sources

The immunisation schedules, developmental milestones, checkup rows, guidance
cards and WHO growth tables in this repository are a **dated snapshot**
(researched 2026-12-18) of published guidance. They are citations for a record
keeper, not clinical advice. Schedules change: check the official source or a
clinician before acting on a row.

The migrations under `internal/store/migrations/` are the authoritative seed.
The seed JSON files used to build them were working files and are not shipped.

## Provenance reports

Every `source_ref` value in the seeded rows names one of three reports, shipped
in `research/` at the path the value cites:

| Report | Covers |
|---|---|
| `research/indonesia-guidelines.md` | Kemenkes KMK 1098/2024 and its amendments (HPV 2025, hexavalent 2026), Permenkes 12/2017, Buku KIA 2024, Permenkes 66/2014 (KPSP), catch-up rules, vitamin A, deworming, vitamin D (IDAI), KN/KF visits |
| `research/us-cdc-aap.md` | CDC 2022 developmental milestones, AAP Bright Futures 2025 periodicity schedule, AAP safe sleep / oral health / breastfeeding, warning signs |
| `research/who-growth-and-feeding.md` | WHO Child Growth Standards LMS tables and licence, z-score rules, corrected age, WHO infant feeding and postnatal care recommendations |

Each report carries its source URLs, access dates and an explicit list of what
could not be verified.

## Sources and reuse terms

The code is MIT (see `LICENSE`). The reference **content** stays under its
publishers' terms; check them before redistributing or commercialising a fork.

| Source | What it backs | Terms |
|---|---|---|
| WHO Child Growth Standards (2006, 2007) | `internal/growthdata` LMS tables | WHO publications are CC BY-NC-SA 3.0 IGO per WHO's copyright policy, but the 2006/2007 reports print "All rights reserved" — the ambiguity is recorded in `research/who-growth-and-feeding.md`. Bundled as an adaptation for non-commercial use with attribution; the WHO logo is not used and WHO is not responsible for the adaptation. Commercial reuse needs WHO's permission. |
| CDC *Learn the Signs. Act Early.* (2022) | `ref_milestone` (`cdc2022`) | US federal government work |
| AAP Bright Futures 2025, AAP policy statements | `ref_checkup` (`bright_futures_2025`), AAP guidance cards | AAP copyright; cited by URL/DOI, not reproduced in bulk |
| Kemenkes RI regulations, Buku KIA 2024 | immunisation schedule, `ref_checkup` (`buku_kia_2024`), KPSP screening ages | Indonesian government publications; titles kept verbatim |
| IDAI schedules and articles | IDAI comparison schedule, vitamin D and catch-up guidance | IDAI copyright; cited and paraphrased |

If in doubt about a reuse question, it is your call to verify — this table is a
map of the sources, not legal advice.

## Updating reference data

Applied migrations are immutable. To correct or extend reference data, add a
new migration (e.g. `0010_…sql`), cite the source URL and retrieval date in the
row's `source_ref`, update the matching report in `research/` if the finding
changed, and run the full test suite (it checks source traceability and the
reference row counts).
