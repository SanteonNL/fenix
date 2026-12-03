---
eigenaar: DE
laatst-gecontroleerd: 03-12-2026
---

# FENIX

## Wat doet deze applicatie?

FENIX (FHIR ENabled Node for Information Exchange) draait in het ziekenhuis en gedraagt zich naar buiten als FHIR-server. Binnen zet FENIX een verzoek om in queries op de bronnen van het ziekenhuis (EPD, bestanden, API's), en levert het resultaat als FHIR-resources.

## Waarom bestaat deze applicatie?

FENIX maakt het mogelijk dat ziekenhuizen data veilig en gecontroleerd delen met HIPS, het dataplatform van Santeon. Het ziekenhuis houdt de zeggenschap over zijn data: er gaat niets naar buiten zonder expliciete goedkeuring. De eerste use case is Cumuluz IBD binnen [HEALTH-RI](https://health-ri.nl): onderzoek met data van patiënten met een chronische darmontsteking (IBD). De achtergrond staat in [fenix_architecture.md](../../fenix_architecture.md).

## Wat valt erbuiten?

- FENIX stuurt zelf geen data naar buiten. FENIX maakt bestanden en geeft links. Het ophalen en doorsturen is voor FLARE, dat nog gepland is.
- Goedkeuring van een export gebeurt buiten FENIX: centraal via een PR, lokaal in het ziekenhuis.

## Waar draait hij op?

- **[Staging-database](../../resources/staging-database.md)**: FENIX laadt de bronnen hierin en voert er de SQL-queries op uit.
- **[Broncache](../../resources/bron-cache.md)**: gedownloade codetabellen (`.cache/sources/`).

## Wie of wat hangt van deze applicatie af?

- **HIPS** (buiten de repo): ontvangt de gede-identificeerde exports, straks via FLARE. Leunt op de FHIR-bulk-export (`Group/[id]/$export`) en de NDJSON-bestanden.
- **FLARE** (buiten de repo, gepland): gaat goedgekeurde exports starten en de bestanden ophalen. Gaat leunen op `$export` en het statusadres.
- **HipsETL, de datasetGenerator** (buiten de repo): importeert FENIX als Go-module, en laadt met een FENIX-config de bronnen in zijn eigen SQLite-staging (alleen als `DS_FENIX_CONFIG_PATH` gezet is). Leunt op de openbare pakketten `github.com/SanteonNL/fenix/config` (`LoadConfig`, `WatermarkPath`, `LoadAllSources`) en `github.com/SanteonNL/fenix/source/sftp`, en op het formaat van de config. Code onder `internal/` kan HipsETL niet importeren: wat HipsETL gebruikt, moet in die openbare pakketten blijven.
- **[HipsETL-codetabellen](../../resources/hipsetl-codetabellen.md)** (buiten de repo, gepland): HipsETL gaat de codetabellen gebruiken die FENIX in het HipsETL-formaat wegschrijft.

## Uit welke onderdelen bestaat hij?

- **Laden**: zet de bronnen in de staging-database.
- **Converteren**: maakt met SQL-queries FHIR-resources van de staging-data.
- **FHIR-API en bulk-export**: beantwoordt zoekverzoeken, Groups en `$export`.
- **Codetabellen**: maakt CodeSystems van de codetabellen van de NZa en het CIBG, en levert ze als terminologie.
- **Datachecks**: meldt wat er afwijkt van het profiel en de datavereisten.
- **De-identificatie**: pseudonimiseert elke export voordat die het ziekenhuis verlaat.

## Codetabellen

### Waarom is dit onderdeel nodig?

Geen enkele FHIR-server biedt de codestelsels van de NZa (DBC-diagnoses, zorgtypen, zorgactiviteiten) en de add-onlijst van het CIBG aan. De codetabellen komen in het SIM on FHIR-model. Daarnaast zet FENIX ze om naar valuesets en codesystemen in de oude SIM-stijl van HipsETL (zie [HipsETL-codetabellen](../../resources/hipsetl-codetabellen.md)).

### Wat doet dit onderdeel in grote lijnen?

1. `-cmd load nza cibg` downloadt de tabellen en zet ze in de staging-database.
2. Bij het starten maakt de API-server er CodeSystems van met de queries in `queries/<bron>/conformance/`.
3. De server levert ze als FHIR-terminologie, en toont ze op `/terminology`.
4. `-cmd conformance` schrijft dezelfde resources als bestanden weg, ook in het HipsETL-formaat.

### Wat zijn de businessregels?

- Een NZa-tabel staat vast op een versie in de config (`puc` en `version`). Een zip die niet die versie is, weigert FENIX.
- Een load doet alleen werk als de versie verandert. Een tabel die al in staging staat met dezelfde `puc` en `version`, laadt FENIX niet opnieuw.
- Het CIBG heeft geen vaste downloadlink. FENIX laadt alleen een nieuwe maand van Farmatec. Kan FENIX de pagina niet lezen, dan blijft de vorige release staan, met een waarschuwing.
- Het CodeSystem `cibg-addon-indicatie` bevat elke indicatie uit de historie. De tekst komt van de laatste release die de indicatie bevat. Staat een indicatie niet meer in de huidige release, dan krijgt hij een `retirementDate`.
- `effectiveDate` begint niet eerder dan de oudste release in de historie. Farmatec houdt 12 maanden online.
- Een volledig CodeSystem uit een bron vervangt het fragment met dezelfde url en versie uit een package.

## De-identificatie

### Waarom is dit onderdeel nodig?

Data voor onderzoek mag het ziekenhuis alleen gepseudonimiseerd verlaten.

### Waarom niet anders?

Zie [ADR 2026-12-03-de-identificatie](../../adr/2026-12-03-de-identificatie.md).

### Wat doet dit onderdeel in grote lijnen?

Na het filteren en vóór het wegschrijven past FENIX op elk vrijgegeven veld een regel toe: hashen, verschuiven, afronden of begrenzen. Een veld zonder regel stopt de export.

### Wat zijn de sub-onderdelen / stappen / businessregels?

Zie [de-identificatie.md](de-identificatie.md).
