---
eigenaar: DE
laatst-gecontroleerd: 03-12-2026
---

# Staging-database

## Gedefinieerd in

In de repo: het blok `staging` in de config, zoals `config/sim-on-fhir-package.yaml`. Daar staat de staging-database in `output/staging.db`, en blijft hij bestaan tussen runs.

## Wat is het en waar is het afhankelijk van?

Een database waarin [FENIX](../applications/fenix/overview.md) de bronnen laadt, één tabel per bestand of per codetabel. De SQL-queries in `queries/` lezen deze tabellen.

Tabellen voor codetabellen:

- `nza_typeringslijst`, `nza_zorgactiviteiten` en `nza_tables` (versie per tabel);
- `cibg_addon`, `cibg_release` en `cibg_history`.

## Waarom bestaat deze resource?

FENIX doet de conversie naar FHIR met SQL-queries. Daarvoor moeten alle bronnen, ook bestanden en API's, eerst als tabellen in één database staan.

## Wie of wat hangt van deze resource af?

- **[FENIX](../applications/fenix/overview.md)**, de API-server: bouwt bij het starten de CodeSystems uit `nza_*` en `cibg_*`. Leunt op die tabelnamen. Een server die al draait ziet een nieuwe load pas na een herstart.
- **De queries in `queries/<bron>/fhir/` en `queries/<bron>/conformance/`**: lezen de tabellen op naam.

## Regels

- De codetabellen moeten in staging staan voordat de API-server start: eerst `-cmd load nza cibg` met een blijvende staging-database, of `serve-all`.
