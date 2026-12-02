# What is FENIX?

**FENIX** stands for **FHIR ENabled Node for Information Exchange**.

It is a FHIR facade: an application deployed inside the hospital that presents itself as a FHIR server to the outside world. Internally, FENIX translates requests into queries against the hospital's source systems (EPD, flat files, APIs), converts the results into FHIR resources, and returns them via standard FHIR operations.

The primary goal of FENIX is to enable secure, controlled data sharing with **HIPS** (Health Information Platform Services), but the same facade can serve any FHIR-compatible consumer — research platforms, quality registries, or other hospital systems.

Key characteristics:

- The hospital retains full data sovereignty — no data is pushed without explicit approval.
- FENIX speaks FHIR outward but connects to non-FHIR source systems inward.
- A dataset export request (YAML + generated FHIR resources) is the unit of governance: it defines what data may be shared, with whom, and how often.

---

![FENIX hospital overview](images/fenix_hospital_overview.drawio.png)

---

#### The driving use case — Cumuluz IBD within HEALTH-RI

The concrete goal that drives FENIX is to supply hospital data for the **Cumuluz IBD use case** — the first secondary use case being piloted within [HEALTH-RI](https://health-ri.nl).

**[HEALTH-RI](https://health-ri.nl)** is the Dutch national health research infrastructure — the full stack of facilities, governance, and tooling required to conduct health research at scale. This includes a **Health Data Access Body (HDAB)** for governed access to sensitive health data, and environments where research use cases can be deployed, integrated, and tested against real hospital data.

Within HEALTH-RI, **PLUGIN** is the component being piloted for federated learning — a model in which algorithms travel to the data rather than the data travelling to a central location. PLUGIN allows a use case to train or validate across multiple hospital datasets without any raw patient data leaving the institution.

**Cumuluz IBD** is the first secondary use case: using Inflammatory Bowel Disease patient data from hospitals for research and analysis. Secondary use means the data was originally collected for care delivery, and is now — with proper governance — made available for a research purpose. To be meaningful in a HEALTH-RI/PLUGIN context it needs structured, FHIR-formatted patient data from participating hospitals: IBD diagnoses, medication, lab results, care plans.

FENIX is the bridge that makes hospital data available in that format:

```
Hospital EPD / source systems
        │
        └── FENIX (FHIR facade)
              │  translates source data to FHIR on request
              │  enforces dataset export request governance
              ▼
        HIPS / HEALTH-RI
              │
              │
              └── Cumuluz IBD use case
                    ← consumes FHIR-formatted IBD data
                    ← first secondary use case tested within HEALTH-RI
```

---

# FENIX — Architecture

![FENIX architecture diagram](images/architecture.drawio.png)

| Annotation | Section |
|---|---|
| ❶ | [SIM on FHIR](#❶-sim-on-fhir) |
| ❷ | [Dataset export request](#❷-dataset-export-request) |
| ❸ | [Approval](#❸-approval) |
| ❹ | [Loading](#❹-loading) |
| ❺ | [How FENIX handles a live FHIR request](#❺-how-fenix-handles-a-live-fhir-request) |
| ❻ | [De-identification](#❻-de-identification) |
| ❼ | [ConceptMap resolution](#❼-conceptmap-resolution) |

---

## ❶ SIM on FHIR

The first annotation in the diagram points to **SIM on FHIR** — the box that sits at the top of the architecture alongside the data sources. It governs the shape of every resource FENIX produces.

**SIM on FHIR** (Santeon Informatie Model on FHIR) is the Santeon FHIR Implementation Guide for secondary use of hospital data. It defines the FHIR profiles, value sets, ConceptMaps, and de-identification rules that FENIX applies when exporting patient data.

| | |
|---|---|
| Repository | [github.com/SanteonNL/sim-on-fhir](https://github.com/SanteonNL/sim-on-fhir) |
| Published IG | [sim-on-fhir IG](https://dlswesanhipsp04.z6.web.core.windows.net/ig/en/index.html) |
| FHIR version | R4 (4.0.1) |

Every dataset export request references this IG:

```yaml
implementation-guide: "https://ig.santeon.nl/sim-on-fhir|0.1.0"
```

This single reference tells FENIX which profiles to validate converted resources against, which ConceptMaps to apply for code translation, and which de-identification rules govern the output by default. The IG is the shared contract between FENIX and the data consumer — if a resource validates against a profile published in the IG, both sides agree on exactly which fields are present and what the codes mean.

---

### What is an Implementation Guide?

A **FHIR Implementation Guide (IG)** is a versioned package that bundles everything a specific use case needs on top of base FHIR: profiles, value sets, ConceptMaps, search parameters, and operational rules — distributed as a single `package.tgz` that any FHIR tooling can download and reference by canonical URL.

Think of it as the contract between producer and consumer: if a server claims conformance to an IG, both sides know exactly which fields are required, which codes are valid, and which operations are supported.

FENIX treats the IG reference in a dataset export request as a dependency declaration: at validation time it fetches the package, finds the matching `StructureDefinition` for each resource type, and validates the converted output against those constraints.

---

### What is a FHIR profile?

The base FHIR standard defines resources like [`Patient`](https://hl7.org/fhir/patient.html) with almost everything optional — it has to, because hospitals worldwide have different requirements. A **profile** is a `StructureDefinition` that constrains a base resource to fit a specific context: it can make fields required, prohibit fields that don't apply, or restrict which values are allowed.

Profiles stack. You start from the international base, derive a national profile, and then derive a hospital-specific profile from that.

```
hl7.org/fhir/Patient          ← international base (everything optional)
        │
        └── nl-core-Patient   ← Dutch national profile (BSN required, Dutch extensions)
                │
                └── ZiekenhuisPatient  ← hospital profile (further restrictions)
```

Each step only describes what *changes* from the parent — this is called the **differential**.

---

#### Example — base Patient StructureDefinition (international)

The base `StructureDefinition` for Patient defines the rules: cardinality (`min`/`max`) and, where applicable, which codes are allowed and how strictly. Below are a few representative fields — the full definition has ~30 elements.

```json
{
  "resourceType": "StructureDefinition",
  "url": "http://hl7.org/fhir/StructureDefinition/Patient",
  "name": "Patient",
  "differential": {
    "element": [
      {
        "id": "Patient.identifier",
        "path": "Patient.identifier",
        "min": 0,
        "max": "*"
      },
      {
        "id": "Patient.gender",
        "path": "Patient.gender",
        "min": 0,
        "max": "1",
        "binding": {
          "strength": "required",
          "valueSet": "http://hl7.org/fhir/ValueSet/administrative-gender"
        }
      },
      {
        "id": "Patient.birthDate",
        "path": "Patient.birthDate",
        "min": 0,
        "max": "1"
      },
      {
        "id": "Patient.maritalStatus",
        "path": "Patient.maritalStatus",
        "min": 0,
        "max": "1",
        "binding": {
          "strength": "extensible",
          "valueSet": "http://hl7.org/fhir/ValueSet/marital-status"
        }
      },
      {
        "id": "Patient.communication.language",
        "path": "Patient.communication.language",
        "min": 1,
        "max": "1",
        "binding": {
          "strength": "preferred",
          "valueSet": "http://hl7.org/fhir/ValueSet/languages"
        }
      }
    ]
  }
}
```

Key observations that explain the profiling choices below:
- `identifier` is `0..*` — the national profile can safely raise it to `1..*`.
- `gender` is already `required`-bound — a profile **cannot** override it with a different ValueSet.
- `maritalStatus` is `extensible` — a profile can tighten or prohibit it.
- `communication.language` is only `preferred` — a profile can tighten it to `required` with a custom ValueSet.

---

#### Deriving a national profile — making a field required

The Dutch **nl-core-Patient** profile extends the base and requires every patient to have a BSN (burgerservicenummer). The `differential` below is the only thing the profile needs to declare — everything else is inherited from the base.

```json
{
  "resourceType": "StructureDefinition",
  "url": "http://nictiz.nl/fhir/StructureDefinition/nl-core-Patient",
  "name": "NlCorePatient",
  "baseDefinition": "http://hl7.org/fhir/StructureDefinition/Patient",
  "differential": {
    "element": [
      {
        "id": "Patient.identifier",
        "path": "Patient.identifier",
        "min": 1
      },
      {
        "id": "Patient.identifier:bsn",
        "path": "Patient.identifier",
        "sliceName": "bsn",
        "min": 1,
        "max": "1",
        "comment": "BSN is mandatory under Dutch law (WGBO).",
        "type": [{ "code": "Identifier" }]
      }
    ]
  }
}
```

`min: 1` means the field is now **required**. A Patient resource that does not include a BSN identifier fails validation against this profile.

---

#### Deriving a hospital profile — prohibiting a field and changing a binding

The hospital extends **nl-core-Patient** further. Two changes:

1. `maritalStatus` is never collected here — **prohibit** it (`max: "0"`) so it cannot accidentally be sent.
2. `communication.language` is `preferred`-bound in the base (any language code is allowed). The hospital tightens this to `required` with a local ValueSet that only contains the languages actually supported in the system.

```json
{
  "resourceType": "StructureDefinition",
  "url": "https://ziekenhuis.nl/fhir/StructureDefinition/ZiekenhuisPatient",
  "name": "ZiekenhuisPatient",
  "baseDefinition": "http://nictiz.nl/fhir/StructureDefinition/nl-core-Patient",
  "differential": {
    "element": [
      {
        "id": "Patient.maritalStatus",
        "path": "Patient.maritalStatus",
        "max": "0",
        "comment": "Not collected; prohibited to prevent accidental disclosure."
      },
      {
        "id": "Patient.communication.language",
        "path": "Patient.communication.language",
        "binding": {
          "strength": "required",
          "valueSet": "https://ziekenhuis.nl/fhir/ValueSet/SupportedLanguages",
          "description": "Only nl-NL, en-GB and de-DE are registered in the EPD."
        }
      }
    ]
  }
}
```

| Change | How | Effect |
|---|---|---|
| Make field required | `min: 1` | Validation fails if the field is absent |
| Prohibit field | `max: "0"` | Validation fails if the field is present |
| Restrict binding | `binding.strength: "required"` + custom `valueSet` | Only codes from that ValueSet are accepted |

Binding strengths go from loose to strict: `example` → `preferred` → `extensible` → `required`. A profile can only tighten a binding, never loosen it.

---

### Why FENIX profiles against base FHIR R4 — the Dutch and European model landscape

#### The three layers of healthcare information modelling

Healthcare information modelling runs through three distinct layers. The top layers define *what* must be captured; the bottom layer defines *how*.

```
┌─────────────────────────────────────────────────────────────────┐
│  Layer 1 — Conceptual models           technology-agnostic      │
│  ZIBs (NL)  ·  EHDS regulation text (EU)                       │
│  No FHIR, no database, no wire format — pure information model  │
└──────────────────────────┬──────────────────────────────────────┘
                           │ expressed as
┌──────────────────────────▼──────────────────────────────────────┐
│  Layer 2 — FHIR Logical Models         still technology-agnostic│
│  StructureDefinition (kind: logical)                            │
│  EHDS EHRxF logical models (EU)                                 │
│  Machine-readable but not yet an implementation profile         │
└──────────────────────────┬──────────────────────────────────────┘
                           │ implemented as
┌──────────────────────────▼──────────────────────────────────────┐
│  Layer 3 — FHIR Profiles               implementation           │
│  StructureDefinition (kind: resource)                           │
│  EU Core · NL Core · hospital profiles                          │
│  Constrain base FHIR resources — deployable software artefacts  │
└─────────────────────────────────────────────────────────────────┘
```

**Layer 1 — Conceptual models**

[ZIBs (Zorginformatiebouwstenen)](https://zibs.nl/wiki/ZIB_Publicatie_2020(NL)) are the Dutch national standard for clinical information models. A ZIB defines *what* information should be captured — its structure, data types, and clinical meaning — without specifying *how* it is stored or exchanged. No FHIR, no database schema, no wire format.

The [EHDS (European Health Data Space)](https://health.ec.europa.eu/ehealth-digital-health-and-care/european-health-data-space_en) regulation operates at the same level of abstraction. The EHDS imposes requirements on member states for health data exchange but does not itself mandate a specific technical format — it works at the policy and concept level.

**Layer 2 — FHIR Logical Models**

A FHIR Logical Model is *expressed* in FHIR syntax (`StructureDefinition` with `kind: logical`) but is not yet an implementation profile. It makes a conceptual model machine-readable without binding it to a specific resource type or implementation. This is the bridge layer.

The [EHDS EHRxF (Electronic Health Record Exchange Format)](https://www.xt-ehr.eu/fhir/models/en/) mandate translates EHDS policy requirements into FHIR Logical Models. Like ZIBs, these models define *what* must be captured — they are technology-agnostic in the sense that they do not mandate how a system stores or serves the data.

**Layer 3 — FHIR Profiles**

This is where conceptual and logical models become deployable software artefacts. A FHIR profile (`StructureDefinition` with `kind: resource`) constrains a base FHIR resource — making fields required, prohibiting unused fields, restricting value sets — as shown in the profile examples above.

---

#### The European FHIR profile landscape

Not all European FHIR profiles originate from EHDS. Several streams exist in parallel, each with different governance and timelines:

| Stream | Published by | Relation to EHDS |
|---|---|---|
| [HL7 Europe base profiles](https://build.fhir.org/ig/hl7-eu/base/) | HL7 Europe | Influenced by EHDS; serves as the EU Core foundation |
| [EHRxF profiles](https://www.xt-ehr.eu/fhir/models/en/) | HL7 Europe / EC | Directly mandated by EHDS; derived from EHRxF logical models |
| [IPS (International Patient Summary)](https://build.fhir.org/ig/HL7/fhir-ips/) | HL7 International | Predates EHDS; now being aligned with EHRxF requirements |
| [HL7 Europe laboratory IG](https://build.fhir.org/ig/hl7-eu/laboratory/) | HL7 Europe | Domain-specific; developed partly in EHDS context |
| MyHealth@EU profiles | EU / eHN | Specifically for cross-border exchange; aligned with EHDS |

Together these converge into what can be called the **EU Core** — the European FHIR profile layer that sits directly above base FHIR R4.

---

#### The Dutch FHIR profile landscape

Nictiz has built the Dutch [nl-core profiles](https://simplifier.net/nictiz-r4-zib2020) based on ZIBs. These are in production use across Dutch healthcare today.

The EHDS mandate changes the foundation for future Dutch profiles. Nictiz will need to publish a **new NL Core derived from EU Core, not from ZIBs**. This is not an update to the current NL Core — it will be a new profile layer, because its parent changes from base FHIR R4 to EU Core.

ZIBs remain relevant as a clinical concept layer, but the FHIR profile chain will change:

```
Current chain:

hl7.org/fhir/R4 (base)
        │
        └── nl-core (Nictiz)     ← based on ZIBs
                │
                └── Hospital profiles


Future chain (expected):

hl7.org/fhir/R4 (base)
        │
        └── EU Core (HL7 Europe) ← based on EHDS EHRxF logical models
                │
                └── new NL Core (Nictiz)  ← based on EU Core, not ZIBs
                        │
                        └── Hospital profiles
```

In addition, VWS, Nictiz, and Cumuluz are developing the **Gezondheids Informatie Model (GIM)** — a new Dutch health information model intended to align Dutch clinical concepts with the European framework. How GIM relates to ZIBs, EU Core, and a future NL Core is not yet defined.

---

#### Decision — profile against base FHIR R4 for now

**Context:** Three overlapping developments make the Dutch FHIR profile landscape unstable:

1. **EU Core is still maturing.** The HL7 Europe profiles are under active development as the EHDS EHRxF mandate is being formalised.
2. **NL Core will be rebuilt, not updated.** A new NL Core derived from EU Core does not yet exist. Building on the current ZIB-based NL Core means inheriting a layer that will be replaced.
3. **GIM is in development.** The relationship between GIM, ZIBs, EU Core, and a future NL Core is undefined.

**Decision:** FENIX profiles its resources directly against **base FHIR R4**, not against NL Core or any intermediate national layer.

This is a **temporary, pragmatic choice**. The goal is to learn and build now, without coupling to a profile layer that is about to be replaced. When a stable NL Core aligned with EU Core is published — and when GIM's relationship to that layer is clear — we will migrate.

**What this means in practice:**

- Profiles in dataset export requests (`implementation-guide` / `profile` fields) reference base FHIR R4 or Santeon-specific profiles built directly on R4.
- We track the [EHDS EHRxF IG](https://www.xt-ehr.eu/fhir/models/en/) and [HL7 Europe base IG](https://build.fhir.org/ig/hl7-eu/base/) to stay informed about what the future NL Core will look like.
- When Nictiz publishes an EU-Core-aligned NL Core, we insert a national profile layer between base R4 and our hospital profiles — changing `baseDefinition` chains, not the data model itself.

---

## Understanding FHIR requests

Before diving into the dataset export request, it helps to understand what a FHIR request looks like and how bulk export works — these concepts underpin everything in ❷ and ❸.

---

### What does a FHIR request look like?

A FHIR request is a plain HTTP GET to a well-known URL. The server returns JSON. No proprietary protocol, no special client — a browser or `curl` is enough.

**Example: search for female patients born after 1980**

```
GET /fhir/Patient?gender=female&birthdate=gt1980-01-01
Accept: application/fhir+json
```

The server responds with a **Bundle** — a JSON envelope that wraps one or more matching resources:

```json
{
  "resourceType": "Bundle",
  "type": "searchset",
  "total": 2,
  "entry": [
    {
      "resource": {
        "resourceType": "Patient",
        "id": "p-1042",
        "name": [
          {
            "family": "De Vries",
            "given": ["Anna"]
          }
        ],
        "gender": "female",
        "birthDate": "1985-03-22",
        "identifier": [
          {
            "system": "https://ziekenhuis.nl/patientnummer",
            "value": "10042"
          },
          {
            "system": "http://fhir.nl/fhir/NamingSystem/bsn",
            "value": "123456789"
          }
        ]
      }
    },
    {
      "resource": {
        "resourceType": "Patient",
        "id": "p-2187",
        "name": [
          {
            "family": "Janssen",
            "given": ["Sophie"]
          }
        ],
        "gender": "female",
        "birthDate": "1991-07-08",
        "identifier": [
          {
            "system": "https://ziekenhuis.nl/patientnummer",
            "value": "21087"
          },
          {
            "system": "http://fhir.nl/fhir/NamingSystem/bsn",
            "value": "987654321"
          }
        ]
      }
    }
  ]
}
```

Every field has a fixed meaning defined by the FHIR standard — `birthDate`, `gender`, `identifier`, and so on are the same across every FHIR server in the world. That is what makes FHIR useful for data exchange: both sides speak the same language without custom mapping.

FENIX receives this kind of request, translates the filters into queries against the hospital's source systems, and returns the result in exactly this format.

---

### FHIR Async Bulk Export — how it works

A regular FHIR search returns a **Bundle** synchronously: one HTTP call, one JSON response, everything in memory. This works for small result sets but breaks down for bulk exports — thousands of patients across multiple resource types won't fit in a single round-trip without timeouts or memory exhaustion.

The [FHIR Bulk Data Access IG](https://hl7.org/fhir/uv/bulkdata/) defines an asynchronous three-step pattern instead.

---

#### Step 1 — kick off

The client sends a `POST` to the `$export` operation on a Group resource. The `Prefer: respond-async` header tells the server not to wait:

```
POST /fhir/Group/oncology-active-2024/$export
Prefer: respond-async
Accept: application/fhir+json
```

The server responds immediately with `202 Accepted` and a `Content-Location` header pointing to a status endpoint. No data is returned yet — the server starts processing in the background.

```
HTTP/1.1 202 Accepted
Content-Location: /fhir/$export-status/run-f3a1c8
```

---

#### Step 2 — poll for completion

The client polls the status URL periodically.

While still running, the server returns `202` with a progress hint:

```
HTTP/1.1 202 Accepted
X-Progress: "processing 3 of 5 resource types"
```

When complete, the server returns `200` with a **manifest** — a JSON list of download URLs, one per resource type:

```json
{
  "transactionTime": "2024-03-15T02:00:00Z",
  "output": [
    { "type": "Patient",   "url": "/fhir/$export-files/run-f3a1c8/Patient.ndjson" },
    { "type": "Condition", "url": "/fhir/$export-files/run-f3a1c8/Condition.ndjson" }
  ]
}
```

---

#### Step 3 — download NDJSON

Each file is downloaded separately. The format is **NDJSON** (newline-delimited JSON): one complete FHIR resource per line, no wrapping array, no commas between lines:

```
{"resourceType":"Patient","id":"a3f2c1...","birthDate":"1975-03-01",...}
{"resourceType":"Patient","id":"9b1e4d...","birthDate":"1962-07-01",...}
```

This is streamable — the client reads line by line without loading the full file into memory.

---

| | Synchronous Bundle | Async bulk (`$export`) |
|---|---|---|
| Response | Single JSON response | NDJSON files, one per resource type |
| Size limit | Breaks above ~10k resources | No practical limit |
| Client model | Wait for response | Kick off → poll → download |
| Memory | All resources in memory at once | Streamed file by file |
| FHIR standard | Core FHIR | [Bulk Data Access IG](https://hl7.org/fhir/uv/bulkdata/) |

For how FENIX implements this pattern end-to-end — including FLARE's role in kicking off, polling, and forwarding to HIPS — see [How the export runs](#how-the-export-runs--async-bulk-vs-synchronous-bundle).

---

## ❷ Dataset export request

The **dataset export request** is the single approved artifact that drives FENIX.
The YAML is the **human-authored source of truth**. From it, FENIX generates the
corresponding FHIR resources automatically — they are never written by hand.

```
oncology-active-2024.yaml          ← human authors this
        │
        └── fenix generate
              ├── Group.json                    ← generated: cohort as FHIR Group (Bulk Cohort profile)
              ├── Parameters.json                ← generated: export query as FHIR $export parameters (_type, _typeFilter, _elements)
              ├── DeidentificationRuleset.json   ← generated: effective ruleset (base + overrides resolved) — see ❻ De-identification
              └── (stored in Git alongside the YAML, committed in the same PR)
```

`Parameters.json` and `DeidentificationRuleset.json` together are the normative pair that fully describes what an export releases and how it is de-identified — see [Coverage](#coverage) in ❻. The YAML that produces them (including its `de-identification` block) is FENIX's own authoring input; it is never exchanged.

---

### The YAML — source of truth

```yaml
# dataset-export-request: oncology-active-2024.yaml

implementation-guide: "https://ig.santeon.nl/sim-on-fhir|0.1.0"  # profiles applied to both cohort filters and exported resources

cohort:
  id: oncology-active-2024
  name: Active oncology patients 2024
  filter:
    - resource: Condition
      params: "code=363346000&clinical-status=active"
    - resource: Encounter
      params: "date=ge2023-01-01&class=IMP"

export-query:
  - resource: Patient
    params: ""
    elements: "id,birthDate,gender"
  - resource: Observation
    params: "code=363346000&status=final&date=ge2023-01-01"
    elements: "id,subject,code,effectiveDateTime,valueQuantity"
  - resource: Condition
    params: "code=363346000&clinical-status=active"
    elements: "id,subject,code,onsetDateTime,clinicalStatus"
  - resource: MedicationStatement
    params: "status=active"
    elements: "id,subject,medicationCodeableConcept,effectivePeriod"
  - resource: CarePlan
    params: "status=active"
    elements: "id,subject,status,period"

frequency:
  mode: on-demand          # on-demand | scheduled
  cron: ~                  # only set when mode is scheduled, e.g. "0 2 * * *"
  cohort-refresh: dynamic  # dynamic = re-evaluate who is in scope each run
                           # snapshot = patient list frozen at first run

de-identification:
  base: "https://ig.santeon.nl/sim-on-fhir/DeidentificationRuleset/santeon-default|0.1.0"  # standard ruleset from the IG
  # no overrides — standard rules apply as-is
```

`elements` per `export-query` entry is what FENIX resolves into the `_elements` parameter of the generated `Parameters` resource — it is the export's own selection of *which fields leave the hospital*, independent of the profile (which bounds what *can* ever appear) and of the `de-identification` ruleset (which decides *how* each selected field is transformed). Every path named or implied by `elements`, for every resource in `export-query`, must be covered by a rule in the effective ruleset — see [Coverage](#coverage) below.

For use cases that require stricter age generalisation, the `de-identification` block can override individual rules. The geboortezorg (maternity care) use case, for example, clamps age to 0–45 instead of the standard 18–85:

```yaml
de-identification:
  base: "https://ig.santeon.nl/sim-on-fhir/DeidentificationRuleset/santeon-default|0.1.0"
  overrides:
    - path: "Patient.birthDate"   # replaces the standard clamp-age for this export
      action: clamp-age
      minAge: 0
      maxAge: 45
      exceptionReason: "Maternity cohort; includes newborns and excludes patients over 45"
```

An override interacts with the base ruleset by **path + action**: same path and action replaces the base rule, `action: none` disables the base rule for that path (an `exceptionReason` is then required), and a new path not present in the base set is added on top of it. `fenix generate` resolves `base` + `overrides` into the effective, self-contained `DeidentificationRuleset.json` — see [Two-layer configuration](#two-layer-configuration) in ❻.

---

### Generated — Group.json (cohort as FHIR Group)

The `cohort` block becomes a FHIR **Group** resource using the Bulk Cohort profile.
The `filter` entries map to `member-filter` extensions, one per resource type.
FENIX evaluates these at runtime to resolve the patient list.

```json
{
  "resourceType": "Group",
  "id": "oncology-active-2024",
  "meta": {
    "profile": [
      "http://hl7.org/fhir/uv/bulkdata/StructureDefinition/bulk-cohort"
    ]
  },
  "type": "person",
  "actual": false,
  "name": "Active oncology patients 2024",
  "extension": [
    {
      "url": "http://hl7.org/fhir/uv/bulkdata/StructureDefinition/member-filter",
      "valueString": "Condition?code=363346000&clinical-status=active"
    },
    {
      "url": "http://hl7.org/fhir/uv/bulkdata/StructureDefinition/member-filter",
      "valueString": "Encounter?date=ge2023-01-01&class=IMP"
    },
    {
      "url": "http://hl7.org/fhir/uv/bulkdata/StructureDefinition/members-refreshed",
      "valueDateTime": "2024-01-15T02:00:00Z"
    }
  ]
}
```

> `members-refreshed` is populated by FENIX at runtime, not generated from the YAML.
> It records when the cohort was last evaluated — useful for auditing and debugging.

---

### Generated — Parameters.json (export query as FHIR $export parameters)

The `export-query` block becomes a FHIR **Parameters** resource that maps directly
to the `Group/[id]/$export` operation parameters defined in the Bulk Data Access IG.

```json
{
  "resourceType": "Parameters",
  "id": "oncology-active-2024-export",
  "parameter": [
    {
      "name": "group-id",
      "valueString": "oncology-active-2024"
    },
    {
      "name": "_type",
      "valueString": "Patient,Observation,Condition,MedicationStatement"
    },
    {
      "name": "_typeFilter",
      "valueString": "Observation?code=363346000&status=final&date=ge2023-01-01"
    },
    {
      "name": "_typeFilter",
      "valueString": "Condition?code=363346000&clinical-status=active"
    },
    {
      "name": "_typeFilter",
      "valueString": "MedicationStatement?status=active"
    },
    {
      "name": "_elements",
      "valueString": "Patient.id,Patient.birthDate,Patient.gender,Observation.id,Observation.subject,Observation.code,Observation.effectiveDateTime,Observation.valueQuantity,Condition.id,Condition.subject,Condition.code,Condition.onsetDateTime,Condition.clinicalStatus,MedicationStatement.id,MedicationStatement.subject,MedicationStatement.medicationCodeableConcept,MedicationStatement.effectivePeriod,CarePlan.id,CarePlan.subject,CarePlan.status,CarePlan.period"
    },
    {
      "name": "_outputFormat",
      "valueString": "application/fhir+ndjson"
    }
  ]
}
```

> `_typeFilter` is the standard Bulk Data IG parameter that scopes which resources
> within a type are included — it is the FHIR representation of the `export-query` entries' `params`.
> `Patient` has no filter so it appears only in `_type`, not in `_typeFilter`.
>
> `_elements` is the standard Bulk Data IG parameter that scopes which *fields* of each
> included resource are released — the FHIR representation of each entry's `elements`.
> Together with `_typeFilter`, `_elements` defines exactly what the export releases;
> this is the input the de-identification ruleset must cover in full (see [Coverage](#coverage)).

---

### Profile validation

Before a converted resource is written to the export output, FENIX validates it against a FHIR profile. Two ways to specify which profile to use:

---

#### Option A — Implementation Guide (top-level, covers cohort and export)

Set `implementation-guide` at the top level of the request YAML. FENIX fetches the IG's package and finds the matching `StructureDefinition` for each resource type — applied to both the `cohort` filters and the `export-query` resources.

```yaml
implementation-guide: "https://ig.santeon.nl/sim-on-fhir"

cohort:
  ...

export-query:
  ...
```

Use this when all (or most) resources in the request are profiled by the same IG. It avoids repeating a profile URL on every entry and ensures cohort filters and exported resources are validated consistently.

The IG used for Santeon exports is the **SIM on FHIR Implementation Guide**:

| Field | Value |
|---|---|
| Canonical URL | `https://ig.santeon.nl/sim-on-fhir` |
| Publisher | Santeon |
| Version | 0.1.0 |
| FHIR version | R4 (4.0.1) |

---

### All three files committed together

```
requests/
└── oncology-active-2024/
    ├── oncology-active-2024.yaml       ← human authors this
    ├── Group.json                       ← generated by fenix generate
    └── Parameters.json                  ← generated by fenix generate
```

The generated files are committed into Git in the same PR as the YAML.
This means reviewers can read either the YAML (human-friendly) or the FHIR JSON
(machine-exact), and the CI pipeline can validate both.
The FHIR JSON is what FENIX actually loads at runtime.

---

### How the export runs — async bulk vs synchronous Bundle

A regular FHIR request returns a **Bundle** synchronously: one HTTP call, one JSON response, everything in memory. This works for small result sets but breaks down for bulk exports of thousands of patients across multiple resource types.

FENIX uses the [FHIR Bulk Data Access IG](https://hl7.org/fhir/uv/bulkdata/) instead. This is an **asynchronous** protocol: kick off the export, poll until it is ready, then download the output as NDJSON files — one file per resource type.

| | Synchronous Bundle | Async bulk (`$export`) |
|---|---|---|
| Response | Single JSON response | NDJSON files, one per resource type |
| Size limit | Breaks above ~10k resources | No practical limit |
| Client model | Wait for response | Kick off → poll → download |
| Memory | All resources in memory at once | Streamed file by file |
| FHIR standard | Core FHIR | [Bulk Data Access IG](https://hl7.org/fhir/uv/bulkdata/) |

---

#### Step 1 — kick off the export

FLARE sends a `POST` to the `$export` operation on the Group resource. The `Prefer` header signals that the client expects an async response:

```
POST /fhir/Group/oncology-active-2024/$export
Prefer: respond-async
Accept: application/fhir+json
```

FENIX responds immediately with `202 Accepted` and a `Content-Location` header pointing to a status endpoint. No data is returned yet — FENIX starts processing in the background.

```
HTTP/1.1 202 Accepted
Content-Location: /fhir/$export-status/run-f3a1c8
```

---

#### Step 2 — poll for completion

FLARE polls the status URL periodically:

```
GET /fhir/$export-status/run-f3a1c8
```

While the export is still running, FENIX returns `202` with a progress indicator:

```
HTTP/1.1 202 Accepted
X-Progress: "processing 3 of 5 resource types"
```

When complete, FENIX returns `200` with a manifest listing the output files:

```json
{
  "transactionTime": "2024-03-15T02:00:00Z",
  "requiresAccessToken": false,
  "output": [
    { "type": "Patient",             "url": "/fhir/$export-files/run-f3a1c8/Patient.ndjson" },
    { "type": "Observation",         "url": "/fhir/$export-files/run-f3a1c8/Observation.ndjson" },
    { "type": "Condition",           "url": "/fhir/$export-files/run-f3a1c8/Condition.ndjson" },
    { "type": "MedicationStatement", "url": "/fhir/$export-files/run-f3a1c8/MedicationStatement.ndjson" }
  ]
}
```

---

#### Step 3 — download the NDJSON files

Each file in `output` is downloaded separately. Each line is one complete FHIR resource — no wrapping array, no commas between lines:

```
# Patient.ndjson
{"resourceType":"Patient","id":"a3f2c1...","birthDate":"1975-03-01",...}
{"resourceType":"Patient","id":"9b1e4d...","birthDate":"1962-07-01",...}
```

The files are already de-identified at this point. FENIX applied the de-identification rules on the Go structs before writing the NDJSON — FLARE receives output that is safe to forward to HIPS without further transformation. See [❻ De-identification](#-de-identification).

---

## ❸ Approval

Approval happens at two levels: **central** (GitHub, once per version) and
**local** (Hospital Approval Service, before every run).

### Central approval — GitHub PR

Governs the *definition* of the request. Required whenever the YAML is
created or changed.

```
fenix generate                         generates Group.json + Parameters.json from YAML
        │
        ▼
PR opened (YAML + Group.json + Parameters.json)
        │
        ▼
CODEOWNERS review
  data steward + privacy officer approve
  checks: cohort scope, exported fields, frequency justification
        │
        ▼
CI checks (automated)
  YAML schema valid · FHIR params known to FENIX
  column allowlist · no free-text · no direct identifiers
        │
        ▼
merge → available in FENIX runtime · audit trail locked
```

### Local approval — Hospital Approval Service

Governs *execution*. Required before every single run, regardless of frequency mode.

| Mode | How local approval works |
|---|---|
| `on-demand` | Staff member initiates the run in the local UI — this act is the approval. |
| `scheduled` | Cron proposes a run. Staff member (or configured auto-approve rule) confirms before FENIX executes. |

> **Central approval** defines what is *allowed*.
> **Local approval** decides what *actually runs*.
> The hospital retains full control over when data leaves the EPD.

---

### FLARE — GitHub approval polling and network access

FENIX is deployed inside the hospital network. In most hospital IT environments outbound connections are permitted but inbound connections from external platforms are not — no external system can reach FENIX directly. This means FENIX cannot be triggered by HIPS or any platform component from the outside.

**FLARE** (FENIX Local Approval, Run, and Export) solves this by inverting the connection direction. FLARE runs locally alongside FENIX and initiates every connection itself — all traffic is outbound from inside the hospital:

```
Hospital network
    FLARE (local agent — all connections outbound)
        │
        ├── ① polls GitHub repo for new / merged export requests
        │         reads YAML + FHIR artefacts after central approval (PR merge)
        │
        ├── ② presents local approval step to hospital staff
        │         (Hospital Approval Service — see Local approval above)
        │
        ├── ③ fires approved export at FENIX (localhost)
        │         POST /fhir/Group/[id]/$export
        │
        ├── ④ polls FENIX until export is complete (localhost)
        │         GET [Content-Location header from 202 response]
        │
        └── ⑤ downloads de-identified NDJSON → forwards to HIPS (outbound)

FENIX itself never accepts an inbound connection from outside the hospital.
```

No inbound firewall port needs to be opened for FENIX. FENIX remains stateless with respect to the destination — it produces output and serves download links; FLARE is the only component that retrieves those files and moves data outward.

---

### Broader landscape — Cumuluz interactions

In the current design FLARE is a FENIX-specific agent. In the broader landscape of the **Cumuluz adapter** within HEALTH-RI, the same interaction pattern — *poll for approved requests → trigger export → retrieve data → forward* — is precisely the kind of orchestration that a **Cumuluz interaction service** could implement natively.

Rather than deploying a separate FLARE binary alongside every FENIX instance, the Cumuluz platform could provide a generic interaction component that:

- speaks FHIR Async Bulk Export (`POST /$export` → poll `Content-Location` → download NDJSON)
- connects to any FENIX endpoint via outbound-only calls (same firewall-friendly pattern)
- handles the approval lifecycle as a Cumuluz-governed workflow

This would make FLARE's role a specialisation of a general Cumuluz interaction capability. FENIX stays unchanged — it receives standard FHIR bulk export calls regardless of who initiates them — while the orchestration logic lives in the Cumuluz layer and can be reused across any FHIR-compliant node, not just FENIX.

---

## End-to-end: dataset export request to FHIR bulk export

This section ties ❷, ❸, and ❻ together into a single walkthrough — from authoring the YAML to HIPS receiving de-identified NDJSON.

---

### Step 1 — author and generate

A human authors a YAML file that defines the cohort, the export query, de-identification rules, and the Implementation Guide to validate against. Running `fenix generate` produces two FHIR artifacts from that YAML:

```
oncology-active-2024.yaml          ← human authors this
        │
        └── fenix generate
              ├── Group.json        ← cohort as FHIR Group (Bulk Cohort profile)
              └── Parameters.json   ← export query as FHIR $export parameters
```

All three files are committed together in a Git PR. The YAML is the human-readable source of truth; the JSON is what FENIX loads at runtime.

---

### Step 2 — central + local approval

Before any data moves, two approval gates must clear:

1. **Central (GitHub PR)** — a data steward and privacy officer review and merge the YAML and generated FHIR JSON. This locks the audit trail and makes the request available to FLARE.
2. **Local (Hospital Approval Service)** — before every single run, a staff member explicitly confirms execution. This step is required regardless of frequency mode (`on-demand` or `scheduled`).

---

### Step 3 — FLARE orchestrates the bulk export

FLARE runs locally alongside FENIX inside the hospital. It never accepts inbound connections — every call is outbound:

```
① polls GitHub repo
      reads merged YAML + Group.json + Parameters.json after central approval

② presents local approval to hospital staff
      waits for confirmation before proceeding

③ kicks off the export at FENIX (localhost)
      POST /fhir/Group/oncology-active-2024/$export
      Prefer: respond-async
      → 202 Accepted + Content-Location: /fhir/$export-status/run-f3a1c8

④ polls FENIX until complete (localhost)
      GET /fhir/$export-status/run-f3a1c8
      → 202 while running (X-Progress header)
      → 200 + manifest JSON when done

⑤ downloads de-identified NDJSON from manifest
      GET /fhir/$export-files/run-f3a1c8/Patient.ndjson
      GET /fhir/$export-files/run-f3a1c8/Observation.ndjson
      ...

⑥ forwards NDJSON to HIPS (outbound)
```

---

### Step 4 — what FENIX does during the export

While FLARE is polling, FENIX runs the full internal pipeline:

```
POST /fhir/Group/[id]/$export received
    → resolve cohort (evaluate member-filter expressions → patient list)
    → for each resource type in _type / _typeFilter:
        load from source → staging DB → SQL queries
        → convert to FHIR Go structs
        → apply ConceptMap translations        (❼)
        → filter by _typeFilter params
        → de-identify                          (❻)
            hash Patient.id + propagate references
            shift all dates ± N days (consistent per patient per run)
            clamp / generalise Patient.birthDate
        → serialize to NDJSON
    → write files
    → serve download manifest
```

De-identification runs on the typed Go structs, before serialization. FLARE therefore receives output that is already safe to forward — no further transformation is needed at the boundary.

---

### Why this design

| Constraint | Solution |
|---|---|
| Hospital blocks inbound connections | FLARE inverts the direction — all calls are outbound from inside the hospital |
| Hospital must retain data sovereignty | Local approval required before every run; FENIX never pushes data anywhere |
| Bulk export too large for a synchronous response | FHIR Async Bulk (`$export` → poll → NDJSON) handles arbitrary sizes without memory limits |
| Data must be de-identified before leaving | De-identification runs inside FENIX on Go structs, before FLARE downloads the NDJSON |

---

## ❹ Loading

Loading is the step that pulls raw data from source systems into the
**staging database**, where it becomes queryable SQL. Only after loading
does the converter run its SQL-to-FHIR queries.

![Loading layer diagram](images/architecture_loading.drawio)

---

### Layer 1 — Sources

The origin systems: **Luscii**, **SIM**, **HIX**. These are external to FENIX
and are never written to — they are read-only data suppliers.

---

### Layer 2 — Connectors

How data leaves a source system:

| Connector | Description |
|---|---|
| `API` | REST call to an external service (e.g. Luscii Vitals API) |
| `Flat file` | CSV files on disk (e.g. SIM export) |
| `Database` | Direct SQL connection to a source database |

---

### Layer 3 — Source (interface)

Each connector maps to a `Source` implementation (`internal/source`).
The `type:` field in config selects which implementation to use — this is a
per-source choice, independent of environment.

| Implementation | Config `type` | What it does |
|---|---|---|
| `LusciiSource` | `api` | Calls the live REST API; typed deserialisation per source |
| `LocalSource` | `local` | Reads all files from `dir`; `.json` and `.csv` auto-detected by extension |
| `nza.Source` | `nza` | Downloads pinned NZa code tables (dbc-pakket) and loads them as CSV, see below |
| `cibg.Source` | `cibg` | Loads the latest CIBG add-on geneesmiddelen list (Farmatec xlsx) when it is a new release, see below |

**`LocalSource` is generic.** It handles both JSON (API-shaped) and CSV files from
the same directory. Switching from live to local — or adding a new source like SIM —
requires no new code, only a `dir` entry in config.

```yaml
sources:
  luscii:
    type: local                   # api | local — per source, not per environment
    dir: "test/data/luscii"       # .json files → JSON parser; .csv files → CSV parser

  hix_patients:                   # flat file source — same type, different format
    type: local
    dir: "data/hix"
    delimiter: ";"

  luscii_live:                    # switch one source to live API without touching others
    type: api
    base_url: "https://vitalsapi.luscii.com"
    api_key: ""
```

Adding a new API source requires one Go file implementing the `Source` interface
and one `case` in `buildSource()`.

#### Code tables — the `nza` source

The NZa code systems (DBC-diagnoses per specialism, zorgtypen, zorgactiviteiten)
are offered by no FHIR server. The source type `nza` (`internal/source/nza`)
downloads the pinned tables of the dbc-pakket from puc.overheid.nl (cached in
`.cache/sources/<name>/`, refused when the zip is not the pinned version),
decodes them from Windows-1252 and loads them like any CSV: `nza_typeringslijst`,
`nza_zorgactiviteiten`, plus `nza_tables` (puc, version and file per table).

```yaml
sources:
  nza:
    type: nza
    tables:
      - {table: typeringslijst, puc: PUC_789350_22, version: "20250501"}
      - {table: zorgactiviteiten, puc: PUC_801981_22, version: "20251001"}
```

The conversion is SQL, as for every other source, with one difference: a code
table is not per patient. Instead of `queries/<source>/fhir/`, its queries live
in `queries/<source>/conformance/`. The API server runs those once at start-up
(`cmd/fenix/sourceconformance.go`) and adds the resources to the conformance
store, so they are served like the resources of a package: read, search by url,
`ValueSet/$expand`, `ValueSet/$validate-code`, `CodeSystem/$lookup` and
`CodeSystem/$validate-code` (with the validity period of each code as the
properties `effectiveDate`, `retirementDate` and `status`). A complete
CodeSystem replaces the fragment of the same url and version from a package.
The tables must be in staging before the server starts: `-cmd load nza` with a
persistent staging database, or `serve-all`.

A load only does work when the version changes: a table that staging already holds
at the configured puc and version (per `nza_tables`) is not downloaded or loaded
again.

#### Code tables — the `cibg` source

The CIBG publishes the add-on geneesmiddelen list every month on Farmatec: per
add-on product (Z-indexnummer) the indications it may be declared for. The source
type `cibg` (`internal/source/cibg`) has no version to pin, because Farmatec has
no fixed download URL. Each load reads the publications page
(`url`, default Farmatec's "actuele publicaties"), finds the "Excel-bestand Add-on
GS <maand> <jaar>" document and compares its G-Standaard month with `cibg_release`
in staging. Only a different release is downloaded (cached in
`.cache/sources/<name>/`) and loaded: the first sheet of the xlsx (read without
an Excel library, `xlsx.go`) into `cibg_addon`, then `cibg_release` (release,
version `yyyy-mm`, published date, document page, file). When the page cannot be
read, the staged release is kept, with a warning.

```yaml
sources:
  cibg:
    type: cibg
```

History: `cibg_history` keeps per release the indications it holds (version,
release, published, code, display, definition). Each load adds the releases that
are missing, from the current release, the "voorgaande publicaties" page
(Farmatec keeps 12 months online, older ones only on request at the CIBG) and
every zip in the cache (`addon-gs-<maand>-<jaar>.zip`). The cache therefore keeps
the history across a new staging database, and an older release obtained from
the CIBG is added by putting its zip there. A month's page on Farmatec is only
read when no release with its publication date is in the history (the month in
its name is not reliable), so an up-to-date load costs two page requests.

`queries/cibg/conformance/codesystem.sql` builds one CodeSystem
`cibg-addon-indicatie`, url `http://farmatec.nl` (the system of the ArtDecor
ValueSet `CIBG_IndicatiesCodelijst` it replaces), version the current G-Standaard
month, with every indication of the history: code `IndicatieNr` (Vektis
COD646-CIBG), display `VerkorteIndicatie` and definition `Indicatie` of the
latest release that holds it, older short texts as designations, and the
properties `effectiveDate` (first day of the first release in the history),
`retirementDate` (last day of the last release, when the current one no longer
holds it) and `status`. `effectiveDate` is bounded by the history: for a code
that was already there in its oldest release it is that month, not the real
start. `IndicatieSoort` (geregistreerd, off-label, ...) is left out: it belongs
to the combination of product and indication, not to the indication.

#### Code tables — how to use them

Both sources are configured in `config/sim-on-fhir-package.yaml`, whose staging
database is persistent (`output/staging.db`). The commands below use that config.

**1. Load (and later: update).** Load writes the tables into staging. It only
downloads and loads what changed: for `nza` a new puc/version in the config, for
`cibg` a new month on Farmatec (plus missing history months). An up-to-date load
takes well under a second, so it is safe to run on a schedule, e.g. monthly for
`cibg`.

```bash
go run ./cmd/fenix -config config/sim-on-fhir-package.yaml -cmd load nza cibg
```

The first `cibg` load fetches the current release and the 12 months of history
Farmatec keeps online (about 20 MB, under a minute). Zips are kept in
`.cache/sources/<source>/`; keep that folder, it is what rebuilds the `cibg`
history in a new staging database.

**2. Serve.** The API server builds the CodeSystems from staging once, at
start-up. Restart it after a load that brought something new; a server that was
already running does not see it.

```bash
go run ./cmd/fenix -config config/sim-on-fhir-package.yaml -cmd serve
```

The start-up log lists per source the number of resources built
("Conformance resources built from source ... resources=30" for nza, 1 for cibg).
`resources=0` or "no such table" means the source is not in staging: load it first.

**3. View.** Three ways, all showing the same resources:

| How | Command or URL |
|---|---|
| Browser | `http://127.0.0.1:8080/terminology`, e.g. `#CodeSystem/http%3A%2F%2Ffarmatec.nl` |
| FHIR API | `GET /r4/CodeSystem/cibg-addon-indicatie`, `GET /r4/CodeSystem?url=http://farmatec.nl`, `CodeSystem/$lookup`, `CodeSystem/$validate-code` (examples in `test/requests/sim-on-fhir.http`) |
| Files | `go run ./cmd/fenix -config config/sim-on-fhir-package.yaml -cmd conformance [source ...]` |

`-cmd conformance` needs no server. It runs only the conformance queries (of the
named sources, or of all) against staging and writes each resource,
pretty-printed, to `<output>/conformance/<source>/<ResourceType>-<id>.json` (in
the timestamped run directory when `output.local.useTimestamp` is on). Unlike
`-cmd convert -sql <file>`, it runs no transforms and no patient conversions of
the other sources. It exits with status 1 when nothing was exported.

**Adding a code table of another source** takes a source type that loads the
table into staging (see `internal/source/nza` or `internal/source/cibg`) and SQL
in `queries/<source>/conformance/*.sql` in the usual row format; serving,
`$lookup`, `$validate-code`, the terminology browser and `-cmd conformance` then
work without further code.

The API server shows everything the conformance store holds at
`http://<host>/terminology`: every CodeSystem and ValueSet, with its origin
(package, folder or source), searchable and filterable by origin. A CodeSystem
shows its concepts with designations and properties (validity, status); a
ValueSet its compose, with links to the CodeSystems and ValueSets it uses, and
its expansion through FENIX's own `ValueSet/$expand` (local, or on a
terminology server). A deep link is `/terminology#CodeSystem/<url>|<version>`.

---

### Layer 4 — Staging database

All loaders write into a shared **staging database** (SQLite by default).
The staging database is a transient, per-run store — it exists only to make
raw source data queryable by the converter's SQL files.

| Config | Behaviour |
|---|---|
| `path: ""` *(default)* | In-memory SQLite — fast, no file written, lost after the run |
| `path: output/staging.db` | Persisted SQLite — survives the run, useful for debugging SQL queries |
| `type: postgres` | PostgreSQL — for shared or production staging environments |

```yaml
database:
  type: sqlite
  # path: ""                    # default: in-memory
  # path: output/staging.db     # persist for debugging
```

---

### Layer 5 — Converter

After loading, the converter reads `.sql` files from `queries/<sourceName>/`
and executes each against the staging database. Each SELECT produces rows
that are assembled into FHIR resources.

The **no-transformation path** (FHIR JSON connector) bypasses the staging
database entirely — data that is already valid FHIR JSON is passed through
directly.

---

#### SQL row format

Every SELECT must return these four reserved columns plus any number of field columns:

| Column | Role |
|---|---|
| `resource_id` | Groups rows into one root resource (e.g. `patient_id`) |
| `id` | This row's own key; child rows reference it via `parent_id` |
| `parent_id` | Id of the parent row; empty string `''` for root rows |
| `fhir_path` | FHIR path at this level: `"Patient"`, `"Patient.name"`, `"Patient.name.coding"` |
| any other column | Leaf field value at this path level |

A query file may contain multiple statements separated by `;`. Each statement handles one depth level. The converter assembles the tree by matching each row's `parent_id` to its parent's `id`. Multiple rows with the same `fhir_path` + `parent_id` become a FHIR array automatically.

Dot-notation in column aliases (e.g. `"subject.reference"`) creates an inline nested object without needing a separate statement.

---

#### Example — Patient (two levels)

```sql
-- Statement 1: root Patient
SELECT
    patient_id  AS resource_id,
    patient_id  AS id,
    ''          AS parent_id,
    'Patient'   AS fhir_path,
    gender,
    birth_date  AS birthDate,
    active
FROM patients;

-- Statement 2: Patient.name[]
-- Two rows for the same patient_id → Patient.name becomes an array of 2 elements.
SELECT
    patient_id  AS resource_id,
    name_id     AS id,
    patient_id  AS parent_id,         -- ← links to Statement 1
    'Patient.name' AS fhir_path,
    name_use    AS "use",
    family,
    given
FROM patient_names;
```

Produces:

```json
{
  "resourceType": "Patient",
  "gender": "male",
  "birthDate": "1980-01-01",
  "name": [
    { "use": "official", "family": "Jansen",    "given": ["Jan"] },
    { "use": "maiden",   "family": "Pietersen", "given": ["Jan"] }
  ]
}
```

---

#### Example — Encounter (three levels: root → type → coding)

```sql
-- Statement 1: root Encounter
-- Dot-notation columns ("period.start", "subject.reference") create inline nested objects.
SELECT
    encounter_id                   AS resource_id,
    encounter_id                   AS id,
    ''                             AS parent_id,
    'Encounter'                    AS fhir_path,
    status,
    start_time                     AS "period.start",
    end_time                       AS "period.end",
    'Patient/' || patient_id       AS "subject.reference"
FROM encounters;

-- Statement 2: Encounter.type[]
SELECT
    encounter_id  AS resource_id,
    type_id       AS id,
    encounter_id  AS parent_id,       -- ← parent is the root Encounter
    'Encounter.type' AS fhir_path,
    type_text     AS text
FROM encounter_type;

-- Statement 3: Encounter.type[i].coding[]
-- parent_id points to type_id (level 2), not encounter_id.
SELECT
    t.encounter_id   AS resource_id,
    tc.coding_id     AS id,
    tc.type_id       AS parent_id,    -- ← parent is an Encounter.type row
    'Encounter.type.coding' AS fhir_path,
    tc.coding_system AS "system",
    tc.coding_code   AS code,
    tc.coding_display AS display
FROM encounter_type_coding tc
JOIN encounter_type t ON t.type_id = tc.type_id;
```

Produces:

```json
{
  "resourceType": "Encounter",
  "status": "finished",
  "period": { "start": "2024-01-01", "end": "2024-01-02" },
  "subject": { "reference": "Patient/p001" },
  "type": [{
    "text": "Consult",
    "coding": [{ "system": "http://snomed.info/sct", "code": "11429006", "display": "Consultation" }]
  }]
}
```

---

#### Example — Observation (category → coding, plus dot-notation)

```sql
-- Statement 1: root Observation
-- Dot-notation: "valueQuantity.value" and "valueQuantity.unit" create a nested object inline.
SELECT
    observation_id                 AS resource_id,
    observation_id                 AS id,
    ''                             AS parent_id,
    'Observation'                  AS fhir_path,
    status,
    effective_date                 AS effectiveDateTime,
    'Patient/' || patient_id       AS "subject.reference",
    value_value                    AS "valueQuantity.value",
    value_unit                     AS "valueQuantity.unit"
FROM observations;

-- Statement 2: Observation.category[]
SELECT
    observation_id  AS resource_id,
    category_id     AS id,
    observation_id  AS parent_id,
    'Observation.category' AS fhir_path,
    category_text   AS text
FROM observation_category;

-- Statement 3: Observation.category[i].coding[]
SELECT
    c.observation_id  AS resource_id,
    cc.coding_id      AS id,
    cc.category_id    AS parent_id,   -- ← parent is an Observation.category row
    'Observation.category.coding' AS fhir_path,
    cc.coding_system  AS "system",
    cc.coding_code    AS code,
    cc.coding_display AS display
FROM observation_category_coding cc
JOIN observation_category c ON c.category_id = cc.category_id;
```

---

#### How parent_id links the levels

```
SQL statement 1    fhir_path="Patient"               id=p001  parent_id=""
SQL statement 2    fhir_path="Patient.name"           id=n1    parent_id=p001   ← child of p001
                   fhir_path="Patient.name"           id=n2    parent_id=p001   ← sibling → array[1]
SQL statement 3    fhir_path="Encounter.type.coding"  id=c1    parent_id=t1     ← child of type row t1
```

The depth can be arbitrarily deep — each level sets `parent_id` to the `id` of its parent statement's row.

---

## ❺ Request

This section covers the real-time request path — what happens when a FHIR consumer sends a search request to FENIX, as opposed to triggering a batch export.

### How does a SearchParameter translate a request filter to a source field?

A FHIR request carries filters as URL parameters:

```
GET /fhir/Patient?language=nl-NL
```

The parameter name `language` is just a string. The server needs to know *which field* on the Patient resource it refers to, and how to evaluate it. That definition lives in a **SearchParameter** resource.

---

#### The SearchParameter resource

A SearchParameter ties a URL parameter name to a FHIRPath expression that points to the field(s) on the resource it searches.

```json
{
  "resourceType": "SearchParameter",
  "url": "https://ziekenhuis.nl/fhir/SearchParameter/Patient-language",
  "code": "language",
  "base": ["Patient"],
  "type": "token",
  "expression": "Patient.communication.language"
}
```

| Field | Role |
|---|---|
| `code` | The URL parameter name (`?language=...`) |
| `base` | Which resource type(s) this applies to |
| `type` | How the value is interpreted: `token` (code), `string`, `date`, `reference`, … |
| `expression` | FHIRPath pointing to the field on the resource |

When the request `?language=nl-NL` arrives, FENIX resolves `language` → SearchParameter → `Patient.communication.language` → token filter on that field.

---

#### How FENIX evaluates a filter — post-conversion on Go structs

FENIX does not push filters down to the source system. Instead it always converts the full source data to FHIR Go structs first, then evaluates the filter directly on those structs using the FHIRPath expression from the SearchParameter. Only matching structs are included in the response Bundle.

```
① Request arrives
   GET /fhir/Patient?language=nl-NL

② SearchParameter resolves the parameter name to a FHIRPath expression
   "language"  →  Patient.communication.language  (type: token)

③ All source rows are loaded and converted to FHIR Patient structs in Go
   ConceptMap (forward): NL → nl-NL,  EN → en-GB,  DE → de-DE

④ The FHIRPath expression is evaluated on each Go struct
   patient.Communication[0].Language.Coding[0].Code == "nl-NL"  →  keep
   patient.Communication[0].Language.Coding[0].Code == "en-GB"  →  drop

⑤ Matching structs are wrapped in a Bundle and returned
```

Because the filter runs after conversion, it operates on FHIR codes already — no reverse ConceptMap lookup is needed. The same struct that was produced by the ConceptMap in step ③ is the one being tested in step ④.

---

#### Filtering by a single code

```
GET /fhir/Patient?language=nl-NL
```

SearchParameter expression `Patient.communication.language` is evaluated on every converted Patient struct. Structs where that field equals the token `nl-NL` are kept; all others are dropped before the Bundle is assembled.

---

#### Filtering by a ValueSet — the `:in` modifier

Instead of a single code you can filter on *all codes in a ValueSet* using the `:in` modifier:

```
GET /fhir/Patient?language:in=https://ziekenhuis.nl/fhir/ValueSet/SupportedLanguages
```

This means: *keep resources whose `communication.language` is any code contained in that ValueSet.*

```
① ValueSet is expanded
   https://.../SupportedLanguages  →  { nl-NL, en-GB, de-DE }

② All source rows are converted to FHIR Patient structs (ConceptMap applied)

③ FHIRPath expression evaluated on each struct
   patient.Communication[x].Language  in  { nl-NL, en-GB, de-DE }  →  keep / drop
```

The ValueSet URI in the request is the same URI that appears as `targetScope` in the ConceptMap — the codes the ConceptMap produces are exactly the codes the ValueSet contains, so the membership check in step ③ always works cleanly.

---

#### Source-level pushdown — not yet implemented

Evaluating filters on Go structs means all source rows are always loaded and converted, even those that will be dropped. For large datasets, pushing the filter down to the source query (SQL `WHERE` clause or API query parameter) before conversion would be more efficient.

This is a planned optimisation. When implemented, it will be configurable per source — sources that support it can use pushdown; others fall back to the post-conversion path described above. Pushdown requires a reverse ConceptMap lookup (FHIR filter code → source code) that is not needed on the current path.

---

## ❻ De-identification

FENIX exports patient data for secondary use — research purposes for which the data was not originally collected. Before that data leaves the hospital, identifiers must be removed or transformed so that the data cannot be traced back to an individual without additional information held by the hospital. This is **pseudonymisation** under GDPR: the data is de-identified, but the hospital retains a key that allows re-identification if legally required.

---

### Pipeline position

De-identification runs on the Go structs, after filtering and before serialisation to NDJSON. Working on typed structs means the full resource shape is available — no string parsing over raw JSON.

```
source data
    → staging DB → SQL queries
    → Go structs
    → filter (FHIRPath / search params)
    → ❻ de-identify              ← here
    → serialize to NDJSON
    → write output files
    → serve download links
```

FLARE, which downloads and forwards to HIPS, receives already-de-identified NDJSON.

---

### Three layers of control

De-identification is the innermost of three layers that together govern what an export releases. Each layer operates on the output of the one above it:

| Layer | Governs | Artefact |
|---|---|---|
| 1 — Profile | What *can* ever appear | The FHIR profile (via `implementation-guide`) — the upper bound on elements |
| 2 — Export query | What *goes* | `export-query`'s `params` (→ `_typeFilter`, which records) and `elements` (→ `_elements`, which fields) |
| 3 — De-identification | *How* it is transformed | The `de-identification` ruleset — hash, shift, clamp, floor, or leave intact |

De-identification never removes elements — that is the query's job (`elements`/`_elements`). The ruleset only decides how each element the query already selected is transformed on its way out.

### Two-layer configuration

The ruleset itself (layer 3 above) is configured at two levels that compose at runtime into one effective, self-contained ruleset.

**Layer 1 — IG standard set (`DeidentificationRuleset`)**

Each Implementation Guide package ships a standard ruleset — an instance of the `DeidentificationRuleset` Logical Model, versioned alongside the IG and addressable by canonical URL (`https://ig.santeon.nl/sim-on-fhir/DeidentificationRuleset/santeon-default`). It defines the default treatment for the elements common to every export using that IG:

```json
{
  "id": "santeon-default",
  "version": "0.1.0",
  "url": "https://ig.santeon.nl/sim-on-fhir/DeidentificationRuleset/santeon-default",
  "rule": [
    {
      "path": "Patient.id",
      "action": "hash",
      "algorithm": "hmac-sha256"
    },
    {
      "path": "Patient.identifier",
      "action": "hash",
      "algorithm": "hmac-sha256"
    },
    {
      "path": "**.ofType(date)",
      "action": "shift",
      "maxDays": 15
    },
    {
      "path": "Patient.birthDate",
      "action": "first-of-month"
    },
    {
      "path": "Patient.birthDate",
      "action": "clamp-age",
      "minAge": 18,
      "maxAge": 85
    }
  ]
}
```

Once `Patient.id` has a `hash` rule, every reference to a Patient anywhere in the export — `Observation.subject`, `RelatedPerson.patient`, whatever a resource happens to call it — is rewritten to the same hashed value automatically. There is no separate list of reference paths to author or maintain: there is never a legitimate reason to hash a resource's id but leave some references to it unrewritten, since that would either leak the original id or break referential integrity.

**Layer 2 — per-export override (YAML)**

The `de-identification` block in the dataset export request YAML references this standard set as `base` and, where an export needs to differ, lists `overrides`. See [The YAML — source of truth](#the-yaml--source-of-truth) for full examples. `fenix generate` resolves `base` + `overrides` into the effective `DeidentificationRuleset.json` — the self-contained artefact actually exchanged; the YAML is FENIX's own authoring input and is never exchanged.

Override semantics, by path + action:

| Scenario | Behaviour |
|---|---|
| Same `path` and `action` as a base rule | Override **replaces** the base rule |
| `action: none` on a base path | Base rule for that path is **disabled** — element released intact (`exceptionReason` required) |
| New `path` not in the base set | Override is **added** on top of the base |
| Base rule whose `path` matches nothing this export selects | Ignored — no error, keeps the shared base usable across exports with different `elements` |

---

### Actions

Every rule specifies an `action`, which determines the parameters it must carry:

| Action | Required parameters | Effect |
|---|---|---|
| `none` | `exceptionReason` | Released unchanged. Never silent — always a documented, deliberate decision. Used for coded values (SNOMED CT, LOINC, UCUM) and booleans that carry no identifying risk. |
| `hash` | `algorithm` | HMAC replaces the value. A `hash` rule on an `id` element also rewrites every reference to that resource type, anywhere in the export, to the same hashed value — automatically, not via a declared list of reference paths. |
| `shift` | `maxDays` | Date/dateTime moved by a random, per-patient, per-export offset drawn from `±maxDays` (never zero). Intervals between a patient's events are preserved. |
| `clamp-age` | `minAge`, `maxAge`, optional `exceptionReason` (when overriding the standard 18–85 range) | Birth dates implying an age outside the range are brought to the nearest boundary. |
| `first-of-month` | *(none)* | Floors a date to the first of its month, removing day precision. |

When more than one rule targets the same element (birth date is the common case), they apply in a fixed order regardless of authoring order: **shift → first-of-month → clamp-age**. Shifting first keeps intervals intact; flooring next removes day precision; clamping last bounds the final released age.

---

### Coverage

Every element `elements`/`_elements` releases, and every `_typeFilter` the export uses, must be covered by a rule in the effective ruleset — a rule that names its path directly, or a path expression (e.g. `**.ofType(date)`) that matches it. An export with an uncovered element or filter is a validation error and must not run.

Coverage is hierarchical: a rule covers the element it names **and every element beneath it**. A `none` rule on `Observation.code` covers `Observation.code.coding.system` and every other descendant without a separate rule for each — one `exceptionReason` accounts for the whole subtree. Where more than one rule covers the same element, the **most specific** one wins — a rule naming `Patient.birthDate` directly overrides `**.ofType(date)` for that element specifically.

`fenix generate` emits a coverage report alongside the effective ruleset — every released element, the rule that covers it, and the resulting action — so a reviewer can confirm at a glance that nothing is uncovered and every `none` carries a reason:

| Element (released) | Covered by rule | Action |
|---|---|---|
| `Patient.id` | `Patient.id` | hash |
| `Patient.birthDate` | `Patient.birthDate` (×2) | first-of-month → clamp-age |
| `Observation.effectiveDateTime` | `**.ofType(date)` | shift |

---

### Execution order per resource

Rules are applied from most specific path to most general — `Patient.birthDate` takes precedence over `**.ofType(date)`:

```
① hash Patient.id
     → every reference to Patient, anywhere, is rewritten to the same hash

② hash Patient.identifier (all slices)

③ Patient.birthDate (fixed order, most specific rule wins):
     shift  →  first-of-month  →  clamp-age (min/max)

④ all other date fields (general rule):
     shift ± N days, consistent per patient
```

The per-patient shift offset and the identifier hashes are derived deterministically from a per-export **seed**, so they are consistent within one export run and unlinkable across runs — see [Pseudonymisation and the per-export seed](#pseudonymisation-and-the-per-export-seed) below.

For related patients who must move together — most commonly mother and child — the link is expressed in the source data itself via a `RelatedPerson` resource connecting the two `Patient` records (`RelatedPerson.relationship` carrying `MTH`/`CHILD` or similar). Both patients' dates are then derived from the same linking identifier and so receive the same shift offset, keeping cross-record intervals intact. A patient with no `RelatedPerson` link uses their own identifier and is shifted independently.

---

### Pseudonymisation and the per-export seed

Identifiers are hashed with HMAC — a *keyed* hash — rather than a plain hash, because a plain hash of a small, enumerable identifier space (BSNs, patient numbers) is trivially reversible by anyone who can hash candidate values. Keying it with a secret the outside world never holds is what makes this **pseudonymisation** under GDPR rather than anonymisation: the hospital, holding the key and the source data, can reverse it; nobody else can.

Each export derives its HMAC seed freshly, per run. The seed governs both identifier hashing and the per-patient date-shift offset, and a conforming export must exhibit two properties:

- **Consistent within a run** — the same source identifier always hashes to the same value, and one patient's dates all shift by the same offset, so referential integrity and temporal relationships survive.
- **Unlinkable across runs** — because the seed changes per export, the same patient exported twice hashes to two different values and shifts by two different offsets. Two deliveries cannot be joined on their contents.

**The key and the seed never leave the hospital.** The HMAC key never appears in the YAML, in generated FHIR artefacts (`Parameters.json`, `DeidentificationRuleset.json`), or in Git:

```
FENIX_DEIDENT_KEY=<base64-encoded secret>   # .env — stays inside the hospital
```

**The run identifier is different: it is not secret, and it is exchanged.** Each export run carries an opaque, non-secret run identifier (e.g. `run-f3a1c8`, already visible in the bulk-export status URL — see [Step 2](#step-2--poll-for-completion)) that names the run without revealing anything about its seed; it may appear in a `Provenance` resource or export metadata. Reversal for a specific patient requires all three of: the run identifier (which seed generation), the key (hospital-held secret), and the source data (the EPD) — combined only inside the hospital.

Only `hash` needs its own reversal procedure, and reversal is recomputation, not decryption: take a candidate identifier from the EPD, recompute `HMAC(key, candidate)` under the seed reconstructed for that run, and compare to the hash in the export. A match identifies the patient — after which every other field on that record, however it was transformed on export, is simply read from the EPD. `shift` needs no separate inversion for this reason; `clamp-age` and `first-of-month` are lossy generalisations and cannot be inverted at all, key or not — precision was discarded, not transformed.

---

### FLARE — the background service

**FLARE** (FENIX Local Approval, Run, and Export) runs locally alongside FENIX and handles the full export lifecycle — from polling for approved requests to forwarding de-identified data to HIPS.

```
FLARE (local, next to FENIX)
        │
        ├── ① polls GitHub repo for new / updated export requests
        │         reads YAML + FHIR artefacts after central approval (PR merge)
        │
        ├── ② presents local approval step to hospital staff
        │         (Hospital Approval Service — see ❸ Approval)
        │
        ├── ③ fires approved export at FENIX
        │         POST /fhir/Group/[id]/$export
        │
        ├── ④ polls FENIX until export is complete
        │         GET [Content-Location header from 202 response]
        │
        └── ⑤ downloads de-identified NDJSON → forwards to HIPS
```

FENIX does not push data anywhere. It produces output and serves links. FLARE is the only component that retrieves those files and moves data onward — keeping FENIX stateless with respect to the destination.

---

## ❼ ConceptMap resolution

When FENIX converts a source row to a FHIR resource, it needs to translate the hospital's internal codes to the standard codes required by the profile. The ConceptMap is the artefact that defines those translation rules.

### What is a ConceptMap?

A **ConceptMap** defines how codes from one system translate to codes in another. A profile says *which* codes are valid in the output (via its ValueSet binding); a ConceptMap says *how to get there* from whatever codes the hospital's source system uses internally.

```
EPD source data          ConceptMap               FHIR output
──────────────           ──────────────────────   ──────────────────────────────
"NL"           ───────►  "NL" → "nl-NL"  ───────► "nl-NL"  ✓ valid per profile
"EN"           ───────►  "EN" → "en-GB"  ───────► "en-GB"  ✓ valid per profile
"DU"           ───────►  no mapping       ───────► error: unmapped source code
```

The profile and ConceptMap are linked by the **ValueSet URI**: the profile binding points to a ValueSet, and the ConceptMap declares the same URI as its `targetScope`. This is how FENIX resolves which ConceptMap to apply to which field.

Each mapping carries a `relationship` that describes how exact the translation is:

| Value | Meaning |
|---|---|
| `equivalent` | The codes mean the same thing |
| `source-is-narrower-than-target` | Source is more specific; target is broader |
| `source-is-broader-than-target` | Source is broader; some detail is lost in translation |
| `not-related-to` | No meaningful relationship — use only to document a deliberate non-mapping |

---

### Step 1 — the ValueSet (target codes)

The profile binding points to a ValueSet that lists all valid output codes. FENIX uses the ValueSet URI as the key to find the right ConceptMap.

```json
{
  "resourceType": "ValueSet",
  "url": "https://ziekenhuis.nl/fhir/ValueSet/SupportedLanguages",
  "name": "SupportedLanguages",
  "compose": {
    "include": [
      {
        "system": "urn:ietf:bcp:47",
        "concept": [
          { "code": "nl-NL", "display": "Dutch (Netherlands)" },
          { "code": "en-GB", "display": "English (United Kingdom)" },
          { "code": "de-DE", "display": "German (Germany)" }
        ]
      }
    ]
  }
}
```

---

### Step 2 — the ConceptMap (translation rules)

The ConceptMap maps from the EPD's internal codes to the standard codes the ValueSet expects. Its `targetScope` matches the ValueSet URI in the profile binding — that is how FENIX links the two.

```json
{
  "resourceType": "ConceptMap",
  "url": "https://ziekenhuis.nl/fhir/ConceptMap/EpdTaalNaarBcp47",
  "name": "EpdTaalNaarBcp47",
  "sourceScope": "https://ziekenhuis.nl/fhir/ValueSet/EpdTaalcodes",
  "targetScope": "https://ziekenhuis.nl/fhir/ValueSet/SupportedLanguages",
  "group": [
    {
      "source": "https://ziekenhuis.nl/fhir/CodeSystem/EpdTaalcodes",
      "target": "urn:ietf:bcp:47",
      "element": [
        {
          "code": "NL",
          "display": "Nederlands",
          "target": [{ "code": "nl-NL", "display": "Dutch (Netherlands)", "relationship": "equivalent" }]
        },
        {
          "code": "EN",
          "display": "Engels",
          "target": [{ "code": "en-GB", "display": "English (United Kingdom)", "relationship": "equivalent" }]
        },
        {
          "code": "DE",
          "display": "Duits",
          "target": [{ "code": "de-DE", "display": "German (Germany)", "relationship": "equivalent" }]
        }
      ]
    }
  ]
}
```

---

### Step 3 — how FENIX resolves it at runtime

When FENIX converts a source row to a FHIR resource:

1. It reads the raw value from the EPD: `"NL"`
2. It checks the profile for `Patient.communication.language` — the binding points to `https://ziekenhuis.nl/fhir/ValueSet/SupportedLanguages`
3. It finds the ConceptMap whose `targetScope` matches that URI
4. It looks up `"NL"` in the ConceptMap and gets `"nl-NL"`
5. It writes `"nl-NL"` into the FHIR output — the resource now validates against the profile

```
① EPD value:  "NL"
② Profile binding → https://.../SupportedLanguages
③ ConceptMap targetScope matches → EpdTaalNaarBcp47
④ Lookup "NL" → "nl-NL"
⑤ FHIR output: "nl-NL"  ✓ valid
```

If no mapping exists for a source code, FENIX raises a conversion error rather than silently producing an invalid resource.
