-- CIBG add-on geneesmiddelen: indicaties → FHIR CodeSystem with history (content complete)
--
-- Tables loaded by the source type cibg (internal/source/cibg), source name "cibg":
--   cibg_history  per release the indications it holds: version (yyyy-mm, the G-Standaard
--                 month), release (e.g. december-2026), published, code (IndicatieNr),
--                 display (VerkorteIndicatie), definition (Indicatie)
--   cibg_release  the current release: release, version, published, url, file
--   cibg_addon    the current list itself, a row per product and indication (not used here)
--
-- Not per patient: the FHIR API server runs every queries/<source>/conformance/*.sql once at
-- start-up and serves the result as conformance resources (read, search by url,
-- ValueSet/$expand, ValueSet/$validate-code, CodeSystem/$lookup, CodeSystem/$validate-code).
--
-- One CodeSystem with every indication of every release in the history:
--   url         http://farmatec.nl, the system of the ArtDecor ValueSet CIBG_IndicatiesCodelijst
--               (2.16.840.1.113883.2.4.3.11.60.124.11.196) that this replaces
--   version     the current release (yyyy-mm)
--   code        IndicatieNr (the Vektis indicatiecode, COD646-CIBG), including 99999999 "Overig"
--   display     VerkorteIndicatie of the latest release that holds the code (Indicatie when it has none)
--   definition  Indicatie of that release (the full text)
--   designation older short texts, use.display "eerdere CIBG-omschrijving"
--   effectiveDate   the first day of the first release in the history that holds the code.
--                   The history starts with the oldest loaded release (Farmatec keeps 12 months
--                   online, the csv datasets from januari 2017 on can be put in the cache, see
--                   internal/source/cibg), so for older codes this is that month, not the real start.
--   retirementDate  the last day of the last release that holds the code, absent while the
--                   current release holds it
--   status          retired when the current release no longer holds the code, else active
-- IndicatieSoort (Geregistreerd, Off-label, Generieke stof indicatie, Overig) is not a property:
-- it belongs to the combination of product and indication, not to the indication.
--
-- Every statement repeats the same CTEs (statements run separately).

-- ── Statement 1: Root CodeSystem ──────────────────────────────────────────
WITH span AS (
    SELECT MIN(version) AS first_version, COUNT(DISTINCT version) AS releases, COUNT(DISTINCT code) AS n
    FROM cibg_history
)
SELECT
    'cibg-addon-indicatie'                  AS resource_id,
    'cibg-addon-indicatie'                  AS id,
    ''                                      AS parent_id,
    'CodeSystem'                            AS fhir_path,
    'http://farmatec.nl'                    AS url,
    r.version                               AS version,
    'CibgAddonIndicatie'                    AS name,
    'Indicaties add-on geneesmiddelen (CIBG)' AS title,
    'active'                                AS status,
    'false'                                 AS experimental,
    r.published                             AS date,
    'CIBG (Farmatec)'                       AS publisher,
    'Indicaties van de add-on geneesmiddelen en stollingsfactoren. Huidige release: G-Standaard '
        || r.release || ', bestand ''' || r.file || ''' (' || r.url || '). '
        || 'Historie: ' || s.releases || ' releases, vanaf ' || s.first_version || '. '
        || 'Omgezet door FENIX (queries/cibg/conformance/codesystem.sql).' AS description,
    'true'                                  AS caseSensitive,
    'complete'                              AS content,
    s.n                                     AS count
FROM cibg_release r
CROSS JOIN span s;

-- ── Statement 2: property definitions ─────────────────────────────────────
WITH props(ord, code, uri, description, type) AS (
    VALUES
        (1, 'effectiveDate',  'http://hl7.org/fhir/concept-properties#effectiveDate',
            'Eerste dag van de eerste release in de FENIX-historie met deze indicatie', 'dateTime'),
        (2, 'retirementDate', 'http://hl7.org/fhir/concept-properties#retirementDate',
            'Laatste dag van de laatste release met deze indicatie (ontbreekt: in de huidige release)', 'dateTime'),
        (3, 'status',         'http://hl7.org/fhir/concept-properties#status',
            'active als de huidige release de indicatie bevat, anders retired', 'code')
)
SELECT
    'cibg-addon-indicatie'                  AS resource_id,
    'cibg-addon-indicatie_property_' || p.ord AS id,
    'cibg-addon-indicatie'                  AS parent_id,
    'CodeSystem.property'                   AS fhir_path,
    p.code                                  AS code,
    p.uri                                   AS uri,
    p.description                           AS description,
    p.type                                  AS type
FROM props p
WHERE EXISTS (SELECT 1 FROM cibg_release)
ORDER BY p.ord;

-- ── Statement 3: concept (code, display and definition of the latest release) ──
WITH ranked AS (
    SELECT h.*, ROW_NUMBER() OVER (PARTITION BY h.code ORDER BY h.version DESC) AS rn
    FROM cibg_history h
)
SELECT
    'cibg-addon-indicatie'                  AS resource_id,
    'cibg-addon-indicatie|' || code         AS id,
    'cibg-addon-indicatie'                  AS parent_id,
    'CodeSystem.concept'                    AS fhir_path,
    code                                    AS code,
    COALESCE(NULLIF(display, ''), definition) AS display,
    NULLIF(definition, '')                  AS definition
FROM ranked
WHERE rn = 1 AND EXISTS (SELECT 1 FROM cibg_release)
ORDER BY CAST(code AS INTEGER), code;

-- ── Statement 4: concept.designation (older short texts) ──────────────────
WITH ranked AS (
    SELECT h.*, ROW_NUMBER() OVER (PARTITION BY h.code ORDER BY h.version DESC) AS rn
    FROM cibg_history h
),
older AS (
    SELECT o.code, o.display, MIN(o.version) AS first_seen
    FROM ranked o
    JOIN ranked c ON c.code = o.code AND c.rn = 1
    WHERE o.rn > 1 AND o.display != '' AND o.display != c.display
    GROUP BY o.code, o.display
)
SELECT
    'cibg-addon-indicatie'                  AS resource_id,
    'cibg-addon-indicatie|' || code || '_designation_' || first_seen || '_' || display AS id,
    'cibg-addon-indicatie|' || code         AS parent_id,
    'CodeSystem.concept.designation'        AS fhir_path,
    'eerdere CIBG-omschrijving'             AS "use.display",
    display                                 AS value
FROM older
WHERE EXISTS (SELECT 1 FROM cibg_release)
ORDER BY CAST(code AS INTEGER), code, first_seen, display;

-- ── Statement 5: concept.property (effectiveDate, retirementDate, status) ──
WITH current_release AS (
    SELECT MAX(version) AS version FROM cibg_history
),
validity AS (
    SELECT h.code,
        MIN(h.version) || '-01' AS effective,
        CASE WHEN MAX(h.version) < (SELECT version FROM current_release)
             THEN DATE(MAX(h.version) || '-01', '+1 month', '-1 day') END AS retirement
    FROM cibg_history h
    WHERE EXISTS (SELECT 1 FROM cibg_release)
    GROUP BY h.code
)
SELECT resource_id, id, parent_id, fhir_path, code, valueDateTime, valueCode FROM (
    SELECT 'cibg-addon-indicatie' AS resource_id, 'cibg-addon-indicatie|' || code || '_property_1' AS id,
           'cibg-addon-indicatie|' || code AS parent_id, 'CodeSystem.concept.property' AS fhir_path,
           'effectiveDate' AS code, effective AS valueDateTime, NULL AS valueCode
    FROM validity
    UNION ALL
    SELECT 'cibg-addon-indicatie', 'cibg-addon-indicatie|' || code || '_property_2', 'cibg-addon-indicatie|' || code,
           'CodeSystem.concept.property', 'retirementDate', retirement, NULL
    FROM validity WHERE retirement IS NOT NULL
    UNION ALL
    SELECT 'cibg-addon-indicatie', 'cibg-addon-indicatie|' || code || '_property_3', 'cibg-addon-indicatie|' || code,
           'CodeSystem.concept.property', 'status', NULL,
           CASE WHEN retirement IS NOT NULL THEN 'retired' ELSE 'active' END
    FROM validity
)
ORDER BY id;
