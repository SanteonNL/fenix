-- CIBG add-on indicaties → HipsETL valueset CIBG_IndicatiesCodelijst
--
-- Written by -cmd conformance cibg as hipsetl/cibg/valuesets/valueset_CIBG_IndicatiesCodelijst.csv,
-- the file HipsETL/valuesets holds (until now built via historische_CIBG_lijst_v2.R and ArtDecor).
-- Same columns, name, system and code format as that file, so HipsETL can take it as it is; the
-- generic export of the FHIR CodeSystem (valueset_CibgAddonIndicatie.csv) is not, because:
--   * HipsETL finds the valueset by the name CIBG_IndicatiesCodelijst;
--   * the hospital data pad the indication code to 8 digits (HipsETL datasource_queries/HIX/
--     chargeitem_hix.sql: RIGHT('0000000' + INDICATIE, 8)) and indicators join on it as text.
-- The FHIR CodeSystem of the same codes is queries/cibg/conformance/codesystem.sql.
--
-- Source: cibg_history (internal/source/cibg), per release (version yyyy-mm) the indications it
-- holds: from the Excel releases on farmatec.nl and from the older csv datasets 2017-2025
-- (dataset-gs-<maand>-<jaar>.zip in the cache dir).
--
-- As the R script did:
--   * every code of every release, text of the latest release that holds it;
--   * a text with "vervallen" (a withdrawn indication) is not used; a code with only such texts
--     is left out;
--   * display = the short text (VerkorteIndicatie / Indicatie_Kort), or the full text when there
--     is none (the 2017 datasets have none); definition = the full text;
--   * code with leading zeros to 8 digits (00000002);
--   * 99999995 and 99999998 (added by the R script) and 99999996 and 99999997 (temporary codes
--     of 2017, added in ArtDecor; in no CIBG file) are added when the CIBG data lack them.
-- Differences: version is the current release (yyyy-mm) instead of the ArtDecor timestamp;
-- conceptOrder follows the code.
--
-- The columns, in order, are the csv columns (conformance.HipsValueSetHeader).

WITH usable AS (
    SELECT version, code, display, definition
    FROM cibg_history
    WHERE LOWER(definition) NOT LIKE '%vervallen%'
),
ranked AS (
    SELECT u.*, ROW_NUMBER() OVER (PARTITION BY CAST(code AS INTEGER) ORDER BY version DESC) AS rn
    FROM usable u
),
latest AS (
    SELECT printf('%08d', CAST(code AS INTEGER))              AS code,
           COALESCE(NULLIF(display, ''), definition)          AS display,
           definition                                         AS definition
    FROM ranked
    WHERE rn = 1
),
santeon(code, display, definition) AS (
    VALUES
        ('99999995',
         'Overig, code voor een geneesmiddel dat bij de betreffende indicatie uitsluitend na machtiging door de verzekeraar vergoed wordt',
         'Overig, code voor een geneesmiddel dat bij de betreffende indicatie uitsluitend na machtiging door de verzekeraar vergoed wordt'),
        ('99999998',
         'Aan dit artikel zijn nog geen indicatieteksten gekoppeld of geregistreerde indicatie nog niet beschikbaar.',
         'Aan dit artikel zijn nog geen indicatieteksten gekoppeld of geregistreerde indicatie nog niet beschikbaar.'),
        ('99999996',
         'Niet nader bepaalde indicatie zonder aanspraak',
         'Deze tijdelijke code is te gebruiken in de periode 1-1-2017 t/m 31-12-2017 als de zorgaanbieder zich aangemeld heeft voor de verlenging van het ingroeimodel, en bepaald kan worden dat de indicatie (hoogstwaarschijnlijk) niet onder de aanspraak op de basisverzekering valt.'),
        ('99999997',
         'Niet nader bepaalde indicatie met aanspraak',
         'Deze tijdelijke code is te gebruiken in de periode 1-1-2017 t/m 31-12-2017 als de zorgaanbieder zich aangemeld heeft voor de verlenging van het ingroeimodel, en bepaald kan worden dat de indicatie (hoogstwaarschijnlijk) onder de aanspraak op de basisverzekering valt.')
),
codes AS (
    SELECT code, display, definition FROM latest
    UNION ALL
    SELECT code, display, definition FROM santeon
    WHERE code NOT IN (SELECT code FROM latest)
)
SELECT
    'CIBG_IndicatiesCodelijst'                      AS valueset_name,
    'http://farmatec.nl'                            AS system,
    c.code                                          AS code,
    c.display                                       AS display,
    c.definition                                    AS definition,
    ''                                              AS ordinalValue,
    (SELECT version FROM cibg_release)              AS version,
    ROW_NUMBER() OVER (ORDER BY c.code)             AS conceptOrder
FROM codes c
ORDER BY c.code;
