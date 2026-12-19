package mcpserver

// JSON Schemas are written by hand (rather than generated from Go structs) for
// two reasons: every property carries ownership guidance the model needs, and the
// signed caller envelope `_identity` must be declared explicitly — the MCP SDK
// validates arguments against these schemas, and an undeclared property would be
// rejected before the handler could explain itself.

// identitySchema is a JSON object *member list* (no outer braces): it is spliced
// into a schema's "properties" object, so wrapping it in braces again would both
// duplicate the brace and produce invalid JSON. A syntax error here does not fail
// at build time — it makes tools/list emit nothing and the client hangs — so
// TestSchemasAreValidJSON guards it.
const identitySchema = `"_identity": {
    "type": "object",
    "description": "Injected by a trusted gateway identity adapter from the authenticated chat session. Never set this yourself — the tracker verifies its HMAC signature and rejects calls without a valid one.",
    "properties": {
      "v": {"type": "integer"},
      "actor_wa_id": {"type": "string"},
      "actor_name": {"type": "string"},
      "chat_id": {"type": "string"},
      "chat_type": {"type": "string", "enum": ["dm", "group"]},
      "message_id": {"type": "string"},
      "issued_at": {"type": "integer"},
      "sig": {"type": "string"}
    },
    "required": ["v", "actor_wa_id", "chat_id", "chat_type", "message_id", "issued_at", "sig"]
  }`

// feedingProperties is shared by record_feeding and correct_event so both
// surfaces accept exactly the same feeding vocabulary.
const feedingProperties = `"mode": {
    "type": "string",
    "enum": ["breastfeeding", "bottle", "breastfeeding_and_bottle"],
    "description": "How the feed was delivered. Use 'breastfeeding' for a direct breastfeed with no bottle, 'bottle' for expressed milk / formula / donor milk only, 'breastfeeding_and_bottle' when a breastfeed was followed or supplemented by a bottle in the same episode."
  },
  "breast_side": {
    "type": "string",
    "enum": ["left", "right", "both", "unknown"],
    "description": "Side(s) offered at the breast. Omit or use 'unknown' when the parent did not say. Not allowed for mode=bottle."
  },
  "duration_min": {
    "type": "integer",
    "minimum": 0,
    "maximum": 240,
    "description": "Minutes at the breast as observed by the parent. This is a DURATION only: never present it, convert it, or reason about it as millilitres of milk. Omit when the parent did not give a duration."
  },
  "transfer_status": {
    "type": "string",
    "enum": ["effective", "uncertain", "unknown"],
    "default": "unknown",
    "description": "What the parent OBSERVED about milk transfer. Use 'effective' only when they explicitly described effective suckling/swallowing; use 'uncertain' when they expressed doubt; use 'unknown' (default) when they said nothing about it. Duration is never evidence of transfer."
  },
  "latch_observed": {
    "type": "boolean",
    "description": "true only if the parent explicitly reported a good/observed latch. false if they reported a poor or absent latch. Omit when unstated — omitted is not false."
  },
  "swallow_observed": {
    "type": "boolean",
    "description": "true only if the parent explicitly reported hearing/seeing swallowing. Omit when unstated."
  },
  "observations": {
    "type": "string",
    "maxLength": 500,
    "description": "The parent's own words about latch, swallowing, or how the feed went. Quote them; do not interpret."
  },
  "amounts": {
    "type": "array",
    "maxItems": 4,
    "description": "Supplementation / expressed milk given in this feed, one entry per kind. Omit when nothing was given by bottle or spoon.",
    "items": {
      "type": "object",
      "properties": {
        "kind": {
          "type": "string",
          "enum": ["hand_expressed_colostrum", "expressed_breast_milk", "formula", "donor_milk"]
        },
        "amount_ml": {
          "type": ["number", "null"],
          "minimum": 0,
          "maximum": 500,
          "description": "Measured volume in ml. Use 0 only when the parent said none was taken. Use null (or omit) when an amount was given but is unknown — never estimate."
        },
        "notes": {"type": "string", "maxLength": 200}
      },
      "required": ["kind"],
      "additionalProperties": false
    }
  },
  "occurred_at": {
    "type": "string",
    "description": "When the feed HAPPENED, if not now. RFC3339 with offset (2026-11-22T03:10:00+07:00), or a local time in the household timezone (2026-11-22T03:10, 2026-11-22 03:10, or 03:10 for today). Omit when the parent is reporting in real time."
  },
  "note": {
    "type": "string",
    "maxLength": 500,
    "description": "Short free-text note from the parent that does not fit the structured fields."
  }`

const recordFeedingSchema = `{
  "type": "object",
  "properties": {
    ` + feedingProperties + `,
    ` + identitySchema + `
  },
  "required": ["mode"],
  "additionalProperties": false
}`

const measurementProperties = `"weight_g": {
    "type": "integer",
    "minimum": 300,
    "maximum": 30000,
    "description": "Measured weight in grams. Omit when weight was not measured at this visit — never send 0 or repeat an earlier value."
  },
  "length_mm": {
    "type": "integer",
    "minimum": 150,
    "maximum": 1500,
    "description": "Measured body length in millimetres. Omit when not measured."
  },
  "head_circumference_mm": {
    "type": "integer",
    "minimum": 150,
    "maximum": 700,
    "description": "Measured head circumference in millimetres. Omit when not measured."
  },
  "occurred_at": {
    "type": "string",
    "description": "When the measurement was taken (a visit or weighing), if not now. RFC3339 with offset, or a local time in the household timezone (2026-11-22T03:10, 2026-11-22 03:10, or 03:10 for today)."
  },
  "note": {
    "type": "string",
    "maxLength": 500,
    "description": "Where/whom it was measured by, or the parent's own words."
  }`

const recordMeasurementSchema = `{
  "type": "object",
  "properties": {
    ` + measurementProperties + `,
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const immunizationProperties = `"vaccine_code": {
    "type": "string",
    "maxLength": 40,
    "description": "Stable lowercase slug matching the reference schedule: hepb, bcg, bopv, dpthbhibipv (hexavalent DPT-HB-Hib-IPV), dpthib (pentavalent/DPT-containing booster), pcv, rv, mr, je; IDAI also uses ipv, dpt; optional vaccines: influenza, varicella, hepa, typhoid, dengue, mmr. Read the exact code from get_immunization_status."
  },
  "dose_no": {
    "type": "integer",
    "minimum": 0,
    "description": "Explicit series position as printed on the record; 0 is the birth dose (HB-0). Never infer a dose number from the order doses were reported."
  },
  "occurred_at": {
    "type": "string",
    "description": "When the vaccine was GIVEN, if not now. RFC3339 with offset (2026-11-22T09:00:00+07:00), or a local time in the household timezone (2026-11-22T09:00, 2026-11-22 09:00, or 09:00 for today)."
  },
  "facility": {
    "type": "string",
    "maxLength": 500,
    "description": "Where it was given (puskesmas, posyandu, clinic, hospital). Omit when not stated."
  },
  "batch_no": {
    "type": "string",
    "maxLength": 500,
    "description": "Vaccine batch/lot number as printed on the vial or card. Omit when not stated."
  },
  "route": {
    "type": "string",
    "maxLength": 500,
    "description": "Route as recorded (e.g. Intramuskular, Subkutan, Oral, Intrakutan). Omit when not stated."
  },
  "site": {
    "type": "string",
    "maxLength": 500,
    "description": "Injection/administration site as recorded (e.g. paha kiri). Omit when not stated."
  },
  "provider": {
    "type": "string",
    "maxLength": 500,
    "description": "Who administered it (name or role). Omit when not stated."
  },
  "note": {
    "type": "string",
    "maxLength": 500,
    "description": "Short free-text note that does not fit the structured fields."
  }`

const recordImmunizationSchema = `{
  "type": "object",
  "properties": {
    ` + immunizationProperties + `,
    ` + identitySchema + `
  },
  "required": ["vaccine_code", "dose_no"],
  "additionalProperties": false
}`

// packProperty is shared by the four status tools so pack selection has one
// vocabulary: omitted = active household pack; '<id>' = that pack; 'all' =
// every seeded source merged.
const packProperty = `"pack": {
    "type": "string",
    "description": "Reference pack to evaluate: omit for the active household pack (NEWBORN_PACK, else the seeded default such as indonesia_default); pass a pack id to select that pack; pass \"all\" to merge every seeded source. Overrides nothing else: an explicit schedule_id or source argument wins. Unknown pack ids are rejected with invalid_argument listing the valid packs."
  }`

const getImmunizationStatusSchema = `{
  "type": "object",
  "properties": {
    "schedule_id": {
      "type": "string",
      "description": "Reference schedule to evaluate: kemenkes_2024_amended_2026 (national programme) or idai_2027 (IDAI comparison + optional vaccines). Overrides pack. Omit to use the active reference pack's immunisation schedule (default: kemenkes_2024_amended_2026)."
    },
    ` + packProperty + `,
    "as_of": {
      "type": "string",
      "description": "Local date to evaluate the schedule at, YYYY-MM-DD (or RFC3339). Omit for today."
    },
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const recordDiaperSchema = `{
  "type": "object",
  "properties": {
    "classification": {
      "type": "string",
      "enum": ["wet", "meconium", "transitional", "mixed", "unknown"],
      "description": "What was in the diaper: 'wet' (urine only), 'meconium' (first dark sticky stools), 'transitional' (greenish-brown changing stools), 'mixed' (urine and stool together), 'unknown' (a change happened but the content was not noted)."
    },
    "occurred_at": {
      "type": "string",
      "description": "When the diaper change HAPPENED, if not now. RFC3339 with offset, or a local time in the household timezone (2026-11-22T03:10, 2026-11-22 03:10, or 03:10 for today)."
    },
    "note": {"type": "string", "maxLength": 500},
    ` + identitySchema + `
  },
  "required": ["classification"],
  "additionalProperties": false
}`

const milestoneProperties = `"milestone_code": {
    "type": "string",
    "maxLength": 64,
    "description": "Reference milestone code from get_milestone_status: cdc:02m:01 (CDC 2022) or kpsp:03m:01 (KPSP). Read the exact code from the status list; never invent one."
  },
  "achieved_at": {
    "type": "string",
    "description": "Local date YYYY-MM-DD when the parent says the milestone happened. Omit when they did not say — omitted means 'noted today', never a guessed date. Must be on/after the birth date and not in the future."
  },
  "observed_by": {
    "type": "string",
    "enum": ["parent", "clinician"],
    "default": "parent",
    "description": "Who observed the milestone: parent (default) or clinician."
  },
  "note": {
    "type": "string",
    "maxLength": 500,
    "description": "Short free-text note from the parent that does not fit the structured fields."
  }`

const recordMilestoneSchema = `{
  "type": "object",
  "properties": {
    ` + milestoneProperties + `,
    ` + identitySchema + `
  },
  "required": ["milestone_code"],
  "additionalProperties": false
}`

const getMilestoneStatusSchema = `{
  "type": "object",
  "properties": {
    "as_of": {
      "type": "string",
      "description": "Local date YYYY-MM-DD to evaluate the checklist at (or RFC3339). Omit for today."
    },
    "include_upcoming": {
      "type": "boolean",
      "default": true,
      "description": "Include items of the next age band when it is within the upcoming window (default 30 days). Default true."
    },
    "source": {
      "type": "string",
      "description": "Optional source_set filter: kpsp, cdc2022 (cdc is accepted as an alias), or all to merge every seeded source. Overrides pack. Omit to use the active reference pack."
    },
    ` + packProperty + `,
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const checkupProperties = `"checkup_code": {
    "type": "string",
    "maxLength": 64,
    "description": "Reference checkup code from get_checkup_status: e.g. kemenkes_kn1, kemenkes_kn2, kemenkes_kn3, kemenkes_shk, bf_newborn, bf_2m, kemenkes_kpsp_03m, kemenkes_vita_6m, kemenkes_weigh_00. Read the exact code from the status list."
  },
  "facility": {
    "type": "string",
    "maxLength": 500,
    "description": "Where it happened (puskesmas, posyandu, clinic, hospital). Omit when not stated."
  },
  "note": {
    "type": "string",
    "maxLength": 500,
    "description": "Short free-text note that does not fit the structured fields."
  }`

const recordCheckupSchema = `{
  "type": "object",
  "properties": {
    ` + checkupProperties + `,
    "occurred_at": {
      "type": "string",
      "description": "When the checkup/scheduled item HAPPENED. Required. RFC3339 with offset (2026-11-22T09:00:00+07:00), or a local time in the household timezone (2026-11-22T09:00, 2026-11-22 09:00, or 09:00 for today)."
    },
    ` + identitySchema + `
  },
  "required": ["checkup_code", "occurred_at"],
  "additionalProperties": false
}`

const getCheckupStatusSchema = `{
  "type": "object",
  "properties": {
    "as_of": {
      "type": "string",
      "description": "Local date YYYY-MM-DD to evaluate the schedule at (or RFC3339). Omit for today."
    },
    "include_weigh": {
      "type": "boolean",
      "default": false,
      "description": "Include the 60 monthly weighing rows and allow a weigh row to be chosen as next. Default false."
    },
    "source": {
      "type": "string",
      "description": "Optional source_set filter: buku_kia_2024, bright_futures_2025 (any seeded source_set), or all to merge every seeded source. Overrides pack. Omit to use the active reference pack."
    },
    ` + packProperty + `,
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const getDueTimelineSchema = `{
  "type": "object",
  "properties": {
    "as_of": {
      "type": "string",
      "description": "Local date YYYY-MM-DD to evaluate the timeline at (or RFC3339). Omit for today."
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 200,
      "description": "Maximum entries to return (default 10). next is computed from the full sorted list, not from the truncated slice."
    },
    ` + packProperty + `,
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const getGuidanceSchema = `{
  "type": "object",
  "properties": {
    "as_of": {
      "type": "string",
      "description": "Local date YYYY-MM-DD to select guidance cards for (or RFC3339). Omit for today."
    },
    "source": {
      "type": "string",
      "description": "Optional ref_source id filter (e.g. S_WHO_IYCF, S_AAP_SLEEP) or all for every source. Overrides pack. Omit to use the active reference pack."
    },
    ` + packProperty + `,
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const getDailySummarySchema = `{
  "type": "object",
  "properties": {
    "date": {
      "type": "string",
      "description": "Local calendar day as YYYY-MM-DD in the household timezone. Omit for today."
    },
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const queryEventsSchema = `{
  "type": "object",
  "properties": {
    "from_date": {"type": "string", "description": "First local day to include, YYYY-MM-DD. Defaults to 7 days before to_date."},
    "to_date": {"type": "string", "description": "Last local day to include, YYYY-MM-DD. Defaults to today."},
    "kind": {
      "type": "string", "enum": ["feeding", "diaper", "measurement", "immunization", "milestone", "checkup", "all"], "description": "Filter by event kind. Default all."},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "description": "Page size, default 50."},
    "offset": {"type": "integer", "minimum": 0, "description": "Rows to skip, for paging. Default 0."},
    "include_void": {"type": "boolean", "description": "Include events that were voided by a correction. Default false."},
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const correctEventSchema = `{
  "type": "object",
  "properties": {
    "event_id": {"type": "string", "description": "The event_id returned when the record was created."},
    "reason": {
      "type": "string",
      "maxLength": 400,
      "description": "Why the record is being changed, in the parent's words. Required: it is stored in the audit history."
    },
    "void": {
      "type": "boolean",
      "description": "true marks the whole record as void (recorded by mistake). Cannot be combined with field changes."
    },
    "occurred_at": {"type": "string", "description": "Corrected occurrence time, same formats as record_feeding."},
    "feeding": {
      "type": "object",
      "description": "Replacement feeding payload — send the COMPLETE corrected feeding record, not just the changed field. Only for feeding events.",
      "properties": {` + feedingProperties + `},
      "required": ["mode"],
      "additionalProperties": false
    },
    "diaper": {
      "type": "object",
      "description": "Replacement diaper payload. Only for diaper events.",
      "properties": {
        "classification": {"type": "string", "enum": ["wet", "meconium", "transitional", "mixed", "unknown"]}
      },
      "required": ["classification"],
      "additionalProperties": false
    },
    "measurement": {
      "type": "object",
      "description": "Replacement growth measurement payload — send the COMPLETE corrected measurement, not just the changed field. Only for measurement events.",
      "properties": {` + measurementProperties + `},
      "additionalProperties": false
    },
    "immunization": {
      "type": "object",
      "description": "Replacement immunization payload — send the COMPLETE corrected dose (vaccine_code and dose_no are required), not just the changed field. Only for immunization events.",
      "properties": {` + immunizationProperties + `},
      "required": ["vaccine_code", "dose_no"],
      "additionalProperties": false
    },
    "milestone": {
      "type": "object",
      "description": "Replacement milestone payload — send the COMPLETE corrected milestone record. Only for milestone events.",
      "properties": {` + milestoneProperties + `},
      "required": ["milestone_code"],
      "additionalProperties": false
    },
    "checkup": {
      "type": "object",
      "description": "Replacement checkup payload — send the COMPLETE corrected checkup record (checkup_code required). Only for checkup events.",
      "properties": {` + checkupProperties + `},
      "required": ["checkup_code"],
      "additionalProperties": false
    },
    "note": {"type": "string", "maxLength": 500},
    ` + identitySchema + `
  },
  "required": ["event_id", "reason"],
  "additionalProperties": false
}`

const getBabyProfileSchema = `{
  "type": "object",
  "properties": {
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const assessGrowthSchema = `{
  "type": "object",
  "properties": {
    "event_id": {
      "type": "string",
      "description": "Measurement event to assess. Omit to assess the most recent measurement."
    },
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

const getGrowthChartSchema = `{
  "type": "object",
  "properties": {
    "indicator": {
      "type": "string",
      "enum": ["weight", "length", "head", "bmi"],
      "description": "Which growth chart: weight-for-age, length/height-for-age, head-circumference-for-age or BMI-for-age. Default weight."
    },
    "from_day": {"type": "integer", "minimum": 0, "maximum": 1856, "description": "First age in days to include in the reference curves. Default 0."},
    "to_day": {"type": "integer", "minimum": 0, "maximum": 1856, "description": "Last age in days to include. Default 1856 (60.98 months)."},
    ` + identitySchema + `
  },
  "additionalProperties": false
}`

// Tool descriptions are written for an LLM reader: what the tool does, what it
// must NOT infer, and what a good call looks like.
const (
	descRecordFeeding = `Record ONE feeding event for the baby. Record what the parent observed — never infer.

Rules that matter:
- A breastfeeding duration is a duration, not an amount of milk. Never convert minutes to millilitres and never claim a breastfeed delivered a volume.
- Only set transfer_status="effective" when the parent explicitly described effective suckling or swallowing. Otherwise "uncertain" (they doubted) or "unknown" (they said nothing).
- Omitting a field means "not recorded". Do not fill gaps with assumptions; never send 0 for an unknown amount (0 means "none taken").
- amount_ml null = an amount was given but is unknown. Omit amounts entirely when no bottle/spoon feed happened.
- Report each feeding once, as one call. If the parent reports a feed and a diaper in one message, call record_feeding and record_diaper separately.

The speaker is identified by the signed envelope injected by a trusted gateway adapter; do not pass a sender id.

One message may report several events — "BAB jam 00.30, terus BAK jam 03.10" — so call the tool once per event, each with its own occurred_at. Dedupe is per event content: an identical call repeated from the same message returns the original event with duplicate=true, while a different event from the same message is stored as its own row.`

	descRecordDiaper = `Record ONE diaper change. classification is required and must be one of wet, meconium, transitional, mixed, unknown. Use "unknown" when a change happened but the parent did not describe the contents — do not guess.

A message that reports several changes ("BAB jam 00.30, BAK jam 03.10") needs one call per change, each with its own occurred_at. An identical repeated call from the same message returns the original record with duplicate=true instead of adding a second row.`

	descRecordMeasurement = `Record ONE growth measurement (weight, length, head circumference) — typically from a clinic visit or a home weighing. At least one of weight_g, length_mm, head_circumference_mm is required.

- Send only what was actually measured: omitting a field means "not measured at this visit" (stored NULL), never 0 and never a value carried over from an earlier visit.
- Record the numbers the parent or clinician reported; never convert units and never compare against growth percentiles or judge whether the baby is growing well.
- Use occurred_at for the date of the visit when it is not being reported in real time.`

	descDailySummary = `Daily totals and the chronological timeline for one local calendar day in the household timezone (default Asia/Jakarta).

Read the response carefully before speaking: counts describe RECORDED events only. A zero means nothing was recorded, not that nothing happened, and data_quality.missing lists the gaps. Never tell a parent the baby is "adequately fed" or "not feeding enough" from these counts — this tool does not assess intake, and you must not invent thresholds.`

	descQueryEvents = `Query recorded events over a date range, newest data paged via limit/offset. Returns actual database rows with their event_id, so use it for questions like "how many wet diapers yesterday", "when was the last feed", or to find an event_id before correcting it. Voided events are excluded unless include_void=true.`

	descCorrectEvent = `Correct or void an existing record, preserving audit history. Send the COMPLETE corrected record (the whole feeding payload, not just the changed field) plus a reason in the parent's words. Nothing is deleted: the previous version is kept in event_revisions and the correction is attributed to the parent who sent it. Use void=true only when the record should not have existed at all.`

	descBabyProfile = `Return the baby profile (name, birth date/time, birth measurements, gestational age, delivery information) and the authorized parents. Birth weight/length/head circumference are profile facts, not growth tracking.`

	descAssessGrowth = `Describe where one growth measurement sits against the WHO Child Growth Standards: weight-for-age, length/height-for-age, BMI-for-age, head-circumference-for-age, and weight-for-length or weight-for-height.

- This is DESCRIPTIVE, not diagnostic: it reports a z-score, the WHO cut-off it falls under ("below -2 SD (WHO cut-off)"), and a percentile derived from z. Never turn it into a diagnosis such as "stunted", "malnourished" or "faltering".
- Requires the child's sex in the profile; with sex missing or unknown every indicator returns not_computed with the reason.
- Uses corrected age for preterm births (GA < 37w0d) until 24 months chronological, and says so in notes. A missing field is "not recorded", never carried forward.`

	descGrowthChart = `Return the data needed to draw a WHO growth chart: the child's measured points (value, z-score, percentile, age in days) and the WHO reference percentile curves (3rd, 15th, 50th, 85th, 97th).

Use indicator weight (default), length, head or bmi. The child's sex must be recorded as male or female; otherwise the response says the chart is unavailable and why — never substitute a default sex.`

	descRecordImmunization = `Record ONE immunisation dose the child received. vaccine_code and dose_no are required; dose_no is the series position printed on the card (0 = birth dose HB-0), never inferred from the order doses are reported.

- Record only what the parent or card states. Omit facility/batch_no/route/site/provider when not stated — omitted means "not recorded", never a guess.
- The dose is matched against the default Kemenkes schedule and returned with matched=true; an unmatched code/dose is still stored with off_schedule=true instead of being rejected.
- To learn the schedule's vaccine codes and which dose is next, call get_immunization_status first.
- Report each dose once as one call: an identical retry returns the original event with duplicate=true.`

	descImmunizationStatus = `Return the child's immunisation schedule status at a local date: for every dose, its due_date, window_end, status (given | due | overdue | not_yet_due | optional | missed), given event details and catch-up hint; plus next_due, the overdue list and the optional-vaccine list.

- Default schedule follows the active reference pack (the seeded default indonesia_default gives kemenkes_2024_amended_2026); pass schedule_id="idai_2027" for the IDAI comparison and optional vaccines, or pack="<id>" / pack="all" to choose another pack; schedule_id always wins over pack. Never assume a US CDC schedule.
- Dates are calendar-based from the local birth date; optional vaccines are listed separately and never mixed into the due list.
- A late dose carries a catch_up object (minimum interval, maximum age, basis, earliest_next_date) and the rule is continue, never restart. When no official catch-up rule exists the hint is omitted rather than invented.
- This reports the schedule position only; it does not decide whether a vaccine is medically appropriate for this child.`

	descRecordMilestone = `Record ONE observed developmental milestone from the reference checklist (CDC 2022 or KPSP). milestone_code must be an exact code read from get_milestone_status.

- Record only what the parent or clinician observed. achieved_at is the local date YYYY-MM-DD the parent says it happened; omit it when not stated (noted today, never guessed).
- observed_by is parent (default) or clinician. A milestone can be recorded once per child; a repeat returns conflict — use correct_event with a milestone payload to amend it.
- This is a surveillance checklist / screening prompt, not a diagnosis. An unobserved item is a prompt to discuss with the clinician at the next checkup, never a finding of delayed development.`

	descMilestoneStatus = `Return the child's developmental milestone checklist at a local date: items grouped into observed | not_observed | upcoming, with the original CDC English text and Indonesian working translation (KPSP is Indonesian original only), band due date, source line and recorded event details. status_text is the English wording for a not-observed item and status_text_id its Indonesian sibling; notes is English and notes_id Indonesian.

- not_observed means "belum terlihat — sampaikan saat kontrol berikutnya" (not yet seen — mention at the next checkup). The status key and label are descriptive: never relabel it as delayed, never compute a percentage score, and never present this as a diagnosis. Official source text (such as KPSP "Penyimpangan") is kept verbatim.
- Age bands use chronological age in completed calendar months. For a preterm birth (GA < 37w0d) under 24 months chronological, a labelled corrected age is included as a secondary field.
- include_upcoming (default true) surfaces the next band's items only when that band is within the upcoming window (30 days).
- source (optional) filters to any seeded source_set (kpsp, cdc2022; cdc is accepted as an alias for cdc2022) or all; pack (optional) selects a reference pack. Omitted uses the active household pack (the seeded default indonesia_default returns kpsp only); pack="all" merges every seeded source (KPSP + CDC 2022). Unknown pack or source values return invalid_argument listing the valid values.`

	descRecordCheckup = `Record ONE checkup or scheduled item (KN1-KN3, SHK, Bright Futures visit, KPSP screening, vitamin A, deworming, monthly weighing) that the parent says happened. checkup_code and occurred_at are required; occurred_at has no date-only shortcut — use a local datetime like "2026-11-22 09:00" if the clock was not reported, and say so in note.

- Record only what was stated: omit facility when unknown. A checkup_code can be recorded once per child; amend with correct_event instead of a second row.
- A recorded checkup is what turns a schedule row to done. Recording a measurement or immunisation in the same window does NOT complete the checkup.`

	descCheckupStatus = `Return the child's checkup/schedule status at a local date: every Kemenkes/Buku KIA and Bright Futures item with window start/end, window_source, status (done | window_open | due | upcoming | not_recorded), what/why text, source line, the recorded event, and an evidence list of immunisation/measurement events inside the window. Hour-based Buku KIA windows also carry window_start_at/window_end_at as RFC3339 timestamps.

- done comes only from a recorded checkup event. Evidence events are listed separately and never complete a checkup.
- A closed window with no record is not_recorded ("tidak ada catatan; bila sudah dilakukan, catat") — never done and never silently overdue.
- Window rules come from each row's window_mode: 'hours' rows get an inclusive hour-based source window from the birth instant (the seeded Buku KIA rows declare 'hours' and carry window_start_at/window_end_at); 'months' rows get a half-open month source window; 'tracker' rows carry window_source "tracker_convention": due at the nominal age (or age_min_hours when set) and open until the next scheduled item of the same source set and kind, or close_at_months when set. Bright Futures rows and derived screening rows are seeded as 'tracker' (bf_3_5d is due at birth+72h via age_min_hours; the last KPSP band has close_at_months=66; bf_5y has close_at_months=72). That split is the tracker's convention, not AAP's.
- include_weigh (default false) includes the 60 monthly weighing rows and allows a weigh row to be selected as next. next is the earliest window_open/due/upcoming item, else the earliest not_recorded row.
- source (optional) filters to one seeded source_set (buku_kia_2024, bright_futures_2025) or all; pack (optional) selects a reference pack. Omitted uses the active household pack (the seeded default indonesia_default returns buku_kia_2024 only); pack="all" merges every seeded source (Buku KIA + Bright Futures). Unknown pack or source values return invalid_argument listing the valid values.`

	descDueTimeline = `Return one date-ordered due timeline across immunisation, checkups and milestone bands for the child at a local date, merging the schedules selected by the active reference pack (or the pack argument). next is the first due/overdue/window_open entry, else the first upcoming entry; it is computed from the full sorted list even when limit truncates items.

- Every entry carries domain (immunization|checkup|milestone), code, title, due_date, status, descriptive status_text/status_text_id and its own source provenance (source id/title/url and source_ref). Milestone bands are one row per (source_set, age_months) with pending_items; overlapping items from one visit remain separate rows and are never merged into a single visit.
- Recently closed checkup windows with no record (window_end within 14 days before as_of) are included and labelled not_recorded. done checkups, given/optional immunisation doses and weigh rows are excluded; immunisation not_yet_due maps to upcoming and missed maps to overdue.
- pack (optional) selects a reference pack: omitted uses the active household pack, "all" merges every seeded source. Unknown pack returns invalid_argument listing the valid ids.
- This is a descriptive merge of schedules from the cited sources, not advice and not a diagnosis.`

	descGuidance = `Return the age-matched parent guidance cards (feeding, sleep, oral, iron, vitamin_d) for the child's completed calendar months at a local date. Several cards may match one topic (for example safe sleep has two). Each card carries the Indonesian text, source line with title and URL, and where professional and national-programme guidance differ, conflict_note (English) and conflict_note_id (Indonesian; prefer it in Indonesian replies).

- Cards are general parent information from the cited sources, not a diagnosis or prescription. Present conflict_note/conflict_note_id neutrally if asked about supplements.
- Age filtering is half-open [age_min_months, age_max_months); an open-ended card has no max.
- source (optional) filters to one ref_source id (for example S_WHO_IYCF, S_AAP_SLEEP) or all; pack (optional) selects a reference pack. Omitted uses the active household pack; the seeded default pack's guidance member is '*', so every seeded source is eligible unless narrowed. Unknown pack or source values return invalid_argument listing the valid values.`
)
