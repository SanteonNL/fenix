---
eigenaar: DE
laatst-gecontroleerd: 03-12-2026
---

# HipsETL-codetabellen

## Gedefinieerd in

In de repo: `-cmd conformance` van [FENIX](../applications/fenix/overview.md) schrijft de bestanden. Ze worden gebruikt in de HipsETL-repository, buiten deze repo.

## Wat is het en waar is het afhankelijk van?

CSV-bestanden met de codetabellen die FENIX bouwt, in het formaat dat HipsETL leest:

- `valuesets/valueset_<naam>.csv`: het platte valueset-formaat van de HipsETL-datasetGenerator;
- `codesystems/<naam>.csv`: het R4csv-formaat van een CodeSystem;
- het informatiebestand met de add-on geneesmiddelen per indicatie van het CIBG (`queries/cibg/info/CIBG_IndicatieGeneesmiddelen.sql`).

Alle bestanden zijn UTF-8 zonder BOM, met `;` als scheidingsteken en CRLF als regeleinde.

## Waarom bestaat deze resource?

HipsETL werkt met valuesets en codesystemen in de oude SIM-stijl. Deze bestanden geven HipsETL dezelfde codetabellen als het SIM on FHIR-model, in dat formaat.

## Wie of wat hangt van deze resource af?

- **HipsETL** (buiten de repo, gepland): gaat deze bestanden gebruiken. HipsETL leest ze nu nog nergens. Gaat leunen op de bestandsnamen, de kolomnamen en de volgorde van de kolommen.
