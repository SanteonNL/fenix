-- NZa code tables → FHIR CodeSystem (content complete)
--
-- Tables loaded by the source type nza (internal/source/nza), source name "nza":
--   nza_typeringslijst    Elektronische Typeringslijst: Specialisme_code_AGB, As_code
--                         (1 zorgtype, 2 zorgvraag, 3 diagnose, 4 behandeling), Component_Code,
--                         Component_omschrijving_kort/_lang, Ingangsdatum, Afloopdatum (yyyymmdd)
--   nza_zorgactiviteiten  Zorgactiviteiten Tabel: Zorgactiviteit_code, Zorgactiviteit_omschrijving,
--                         Ingangsdatum, Einddatum (yyyymmdd)
--   nza_tables            per loaded table: table_name, puc, version, file
--
-- Not per patient: the FHIR API server runs every queries/<source>/conformance/*.sql once at
-- start-up and serves the result as conformance resources (read, search by url,
-- ValueSet/$expand, ValueSet/$validate-code, CodeSystem/$lookup, CodeSystem/$validate-code).
-- A complete CodeSystem replaces the fragment of the same url and version from a package.
--
-- The same CodeSystems as sim-on-fhir's _syncDefinitions.py fetch (ids, urls, version, properties):
--   nza-dbc-diagnose-<spec>  urn:oid:2.16.840.1.113883.2.4.3.27.15.4.<spec without leading zeros>
--   nza-zorgtype             https://declaratie.nza.nl/zorgtype (the same codes in every specialism)
--   nza-zorgactiviteit       urn:oid:2.16.840.1.113883.2.4.3.27.15.5
-- The OIDs are an assumption (not confirmed in a public OID register).
--
-- Per concept, from all rows (validity periods) of the code:
--   display          the description of the latest period (on a tie, e.g. zorgtype rows of
--                    several specialisms that differ only in case: the highest by text)
--   designation      older descriptions, use.display "eerdere NZa-omschrijving"
--   effectiveDate    the first Ingangsdatum
--   retirementDate   the last end date, absent while one period is still open
--   status           retired when retirementDate lies before today, else active
--
-- Every statement repeats the same CTEs (statements run separately).

-- ── Statement 1: Root CodeSystem ──────────────────────────────────────────
WITH nza_rows AS (
    SELECT DISTINCT
        'urn:oid:2.16.840.1.113883.2.4.3.27.15.4.' || CAST(CAST(Specialisme_code_AGB AS INTEGER) AS TEXT) AS system,
        'nza-dbc-diagnose-' || Specialisme_code_AGB         AS cs_id,
        'NzaDbcDiagnose' || Specialisme_code_AGB            AS cs_name,
        'DBC-diagnosen specialisme ' || Specialisme_code_AGB AS what,
        'typeringslijst'                                    AS table_name,
        Component_Code                                      AS code,
        COALESCE(NULLIF(Component_omschrijving_lang, ''), Component_omschrijving_kort) AS display,
        NULLIF(Ingangsdatum, '')                            AS start_date,
        NULLIF(Afloopdatum, '')                             AS end_date
    FROM nza_typeringslijst
    WHERE As_code = '3' AND Component_Code != ''
    UNION
    SELECT DISTINCT
        'https://declaratie.nza.nl/zorgtype', 'nza-zorgtype', 'NzaZorgtype', 'Zorgtypen', 'typeringslijst',
        Component_Code,
        COALESCE(NULLIF(Component_omschrijving_lang, ''), Component_omschrijving_kort),
        NULLIF(Ingangsdatum, ''), NULLIF(Afloopdatum, '')
    FROM nza_typeringslijst
    WHERE As_code = '1' AND Component_Code != ''
    UNION
    SELECT DISTINCT
        'urn:oid:2.16.840.1.113883.2.4.3.27.15.5', 'nza-zorgactiviteit', 'NzaZorgactiviteit', 'Zorgactiviteiten', 'zorgactiviteiten',
        Zorgactiviteit_code, Zorgactiviteit_omschrijving,
        NULLIF(Ingangsdatum, ''), NULLIF(Einddatum, '')
    FROM nza_zorgactiviteiten
    WHERE Zorgactiviteit_code != ''
),
code_systems AS (
    SELECT r.cs_id, r.cs_name, r.system, r.what, t.version, t.puc, t.file, COUNT(DISTINCT r.code) AS n
    FROM nza_rows r
    JOIN nza_tables t ON t.table_name = r.table_name
    GROUP BY r.cs_id, r.cs_name, r.system, r.what, t.version, t.puc, t.file
)
SELECT
    cs_id                                   AS resource_id,
    cs_id                                   AS id,
    ''                                      AS parent_id,
    'CodeSystem'                            AS fhir_path,
    system                                  AS url,
    version                                 AS version,
    cs_name                                 AS name,
    what || ' (NZa)'                        AS title,
    'active'                                AS status,
    'false'                                 AS experimental,
    'Nederlandse Zorgautoriteit (NZa)'      AS publisher,
    what || ' uit het NZa dbc-pakket, bestand ''' || file || ''' (' || puc || '). '
        || 'Omgezet door FENIX (queries/nza/conformance/codesystem.sql). De OID is een aanname.' AS description,
    'true'                                  AS caseSensitive,
    'complete'                              AS content,
    n                                       AS count
FROM code_systems;

-- ── Statement 2: property definitions ─────────────────────────────────────
WITH nza_rows AS (
    SELECT DISTINCT 'nza-dbc-diagnose-' || Specialisme_code_AGB AS cs_id, 'typeringslijst' AS table_name
    FROM nza_typeringslijst WHERE As_code = '3' AND Component_Code != ''
    UNION
    SELECT 'nza-zorgtype', 'typeringslijst' FROM nza_typeringslijst WHERE As_code = '1' AND Component_Code != ''
    UNION
    SELECT 'nza-zorgactiviteit', 'zorgactiviteiten' FROM nza_zorgactiviteiten WHERE Zorgactiviteit_code != ''
),
props(ord, code, uri, description, type) AS (
    VALUES
        (1, 'effectiveDate',  'http://hl7.org/fhir/concept-properties#effectiveDate',
            'Eerste ingangsdatum van de code in de NZa-tabel', 'dateTime'),
        (2, 'retirementDate', 'http://hl7.org/fhir/concept-properties#retirementDate',
            'Laatste afloopdatum van de code in de NZa-tabel (ontbreekt: nog geldig)', 'dateTime'),
        (3, 'status',         'http://hl7.org/fhir/concept-properties#status',
            'active of retired, op de dag van omzetten', 'code')
)
SELECT
    r.cs_id                                 AS resource_id,
    r.cs_id || '_property_' || p.ord        AS id,
    r.cs_id                                 AS parent_id,
    'CodeSystem.property'                   AS fhir_path,
    p.code                                  AS code,
    p.uri                                   AS uri,
    p.description                           AS description,
    p.type                                  AS type
FROM (SELECT DISTINCT r.cs_id FROM nza_rows r JOIN nza_tables t ON t.table_name = r.table_name) r
CROSS JOIN props p
ORDER BY r.cs_id, p.ord;

-- ── Statement 3: concept (code + current display) ─────────────────────────
WITH nza_rows AS (
    SELECT DISTINCT
        'nza-dbc-diagnose-' || Specialisme_code_AGB AS cs_id, 'typeringslijst' AS table_name,
        Component_Code AS code,
        COALESCE(NULLIF(Component_omschrijving_lang, ''), Component_omschrijving_kort) AS display,
        NULLIF(Ingangsdatum, '') AS start_date, NULLIF(Afloopdatum, '') AS end_date
    FROM nza_typeringslijst WHERE As_code = '3' AND Component_Code != ''
    UNION
    SELECT DISTINCT 'nza-zorgtype', 'typeringslijst', Component_Code,
        COALESCE(NULLIF(Component_omschrijving_lang, ''), Component_omschrijving_kort),
        NULLIF(Ingangsdatum, ''), NULLIF(Afloopdatum, '')
    FROM nza_typeringslijst WHERE As_code = '1' AND Component_Code != ''
    UNION
    SELECT DISTINCT 'nza-zorgactiviteit', 'zorgactiviteiten', Zorgactiviteit_code, Zorgactiviteit_omschrijving,
        NULLIF(Ingangsdatum, ''), NULLIF(Einddatum, '')
    FROM nza_zorgactiviteiten WHERE Zorgactiviteit_code != ''
),
ranked AS (
    SELECT r.*, ROW_NUMBER() OVER (PARTITION BY r.cs_id, r.code
                                   ORDER BY COALESCE(r.start_date, '') DESC, COALESCE(r.end_date, '99999999') DESC, r.display DESC) AS rn
    FROM nza_rows r
    JOIN nza_tables t ON t.table_name = r.table_name
)
SELECT
    cs_id                                   AS resource_id,
    cs_id || '|' || code                    AS id,
    cs_id                                   AS parent_id,
    'CodeSystem.concept'                    AS fhir_path,
    code                                    AS code,
    display                                 AS display
FROM ranked
WHERE rn = 1
ORDER BY cs_id, code;

-- ── Statement 4: concept.designation (older descriptions) ─────────────────
WITH nza_rows AS (
    SELECT DISTINCT
        'nza-dbc-diagnose-' || Specialisme_code_AGB AS cs_id, 'typeringslijst' AS table_name,
        Component_Code AS code,
        COALESCE(NULLIF(Component_omschrijving_lang, ''), Component_omschrijving_kort) AS display,
        NULLIF(Ingangsdatum, '') AS start_date, NULLIF(Afloopdatum, '') AS end_date
    FROM nza_typeringslijst WHERE As_code = '3' AND Component_Code != ''
    UNION
    SELECT DISTINCT 'nza-zorgtype', 'typeringslijst', Component_Code,
        COALESCE(NULLIF(Component_omschrijving_lang, ''), Component_omschrijving_kort),
        NULLIF(Ingangsdatum, ''), NULLIF(Afloopdatum, '')
    FROM nza_typeringslijst WHERE As_code = '1' AND Component_Code != ''
    UNION
    SELECT DISTINCT 'nza-zorgactiviteit', 'zorgactiviteiten', Zorgactiviteit_code, Zorgactiviteit_omschrijving,
        NULLIF(Ingangsdatum, ''), NULLIF(Einddatum, '')
    FROM nza_zorgactiviteiten WHERE Zorgactiviteit_code != ''
),
ranked AS (
    SELECT r.*, ROW_NUMBER() OVER (PARTITION BY r.cs_id, r.code
                                   ORDER BY COALESCE(r.start_date, '') DESC, COALESCE(r.end_date, '99999999') DESC, r.display DESC) AS rn
    FROM nza_rows r
    JOIN nza_tables t ON t.table_name = r.table_name
),
older AS (
    SELECT o.cs_id, o.code, o.display, MIN(COALESCE(o.start_date, '')) AS first_seen
    FROM ranked o
    JOIN ranked c ON c.cs_id = o.cs_id AND c.code = o.code AND c.rn = 1
    WHERE o.rn > 1 AND o.display IS NOT NULL AND o.display != '' AND o.display != c.display
    GROUP BY o.cs_id, o.code, o.display
)
SELECT
    cs_id                                   AS resource_id,
    cs_id || '|' || code || '_designation_' || first_seen || '_' || display AS id,
    cs_id || '|' || code                    AS parent_id,
    'CodeSystem.concept.designation'        AS fhir_path,
    'eerdere NZa-omschrijving'              AS "use.display",
    display                                 AS value
FROM older
ORDER BY cs_id, code, first_seen, display;

-- ── Statement 5: concept.property (effectiveDate, retirementDate, status) ──
WITH nza_rows AS (
    SELECT DISTINCT
        'nza-dbc-diagnose-' || Specialisme_code_AGB AS cs_id, 'typeringslijst' AS table_name,
        Component_Code AS code,
        NULLIF(Ingangsdatum, '') AS start_date, NULLIF(Afloopdatum, '') AS end_date
    FROM nza_typeringslijst WHERE As_code = '3' AND Component_Code != ''
    UNION
    SELECT DISTINCT 'nza-zorgtype', 'typeringslijst', Component_Code, NULLIF(Ingangsdatum, ''), NULLIF(Afloopdatum, '')
    FROM nza_typeringslijst WHERE As_code = '1' AND Component_Code != ''
    UNION
    SELECT DISTINCT 'nza-zorgactiviteit', 'zorgactiviteiten', Zorgactiviteit_code, NULLIF(Ingangsdatum, ''), NULLIF(Einddatum, '')
    FROM nza_zorgactiviteiten WHERE Zorgactiviteit_code != ''
),
validity AS (
    SELECT r.cs_id, r.code,
        MIN(r.start_date) AS first_start,
        CASE WHEN SUM(CASE WHEN r.end_date IS NULL THEN 1 ELSE 0 END) > 0 THEN NULL ELSE MAX(r.end_date) END AS last_end
    FROM nza_rows r
    JOIN nza_tables t ON t.table_name = r.table_name
    GROUP BY r.cs_id, r.code
),
iso AS (
    SELECT cs_id, code,
        CASE WHEN first_start IS NOT NULL
             THEN SUBSTR(first_start, 1, 4) || '-' || SUBSTR(first_start, 5, 2) || '-' || SUBSTR(first_start, 7, 2) END AS effective,
        CASE WHEN last_end IS NOT NULL
             THEN SUBSTR(last_end, 1, 4) || '-' || SUBSTR(last_end, 5, 2) || '-' || SUBSTR(last_end, 7, 2) END AS retirement
    FROM validity
)
SELECT resource_id, id, parent_id, fhir_path, code, valueDateTime, valueCode FROM (
    SELECT cs_id AS resource_id, cs_id || '|' || code || '_property_1' AS id, cs_id || '|' || code AS parent_id,
           'CodeSystem.concept.property' AS fhir_path, 'effectiveDate' AS code, effective AS valueDateTime, NULL AS valueCode
    FROM iso WHERE effective IS NOT NULL
    UNION ALL
    SELECT cs_id, cs_id || '|' || code || '_property_2', cs_id || '|' || code,
           'CodeSystem.concept.property', 'retirementDate', retirement, NULL
    FROM iso WHERE retirement IS NOT NULL
    UNION ALL
    SELECT cs_id, cs_id || '|' || code || '_property_3', cs_id || '|' || code,
           'CodeSystem.concept.property', 'status', NULL,
           CASE WHEN retirement IS NOT NULL AND retirement < DATE('now') THEN 'retired' ELSE 'active' END
    FROM iso
)
ORDER BY id;
