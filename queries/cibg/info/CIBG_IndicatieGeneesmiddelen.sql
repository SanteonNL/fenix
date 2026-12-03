-- CIBG add-on geneesmiddelen per indicatie → HipsETL info file
--
-- Written by -cmd conformance cibg as hipsetl/cibg/info/CIBG_IndicatieGeneesmiddelen.csv, next to
-- the valueset CIBG_IndicatiesCodelijst. Not a valueset: it tells which add-on medicines may be
-- declared for each indication code, which the DGM classification in HipsETL
-- (indicatoren/dimensies/dim_dgm_indicatie.csv, DGMIndicatieFDB) often depends on, e.g. anti-CD20
-- for MS or a PD-(L)1 inhibitor for NSCLC. The indication texts alone do not always name the medicine.
--
-- Source: cibg_addon (internal/source/cibg), the current release: a row per product (ZindexNr) and
-- indication (IndicatieNr). Only codes in the current release; codes that left the list earlier
-- have no medicines here.
--
-- One row per indication code (8 digits, as in the valueset); values sorted and joined with " | ":
--   werkzameStoffen   WerkzameStof of the products, upper case
--   atcCodes          ATC_Code of the products
--   indicatieSoorten  IndicatieSoort (Geregistreerd, Off-label, Generieke stof indicatie, Overig)
--   version           the current release (yyyy-mm)

WITH pairs AS (
    SELECT DISTINCT
        printf('%08d', CAST(TRIM(IndicatieNr) AS INTEGER)) AS code,
        UPPER(TRIM(WerkzameStof))                         AS substance,
        TRIM(ATC_Code)                                    AS atc,
        TRIM(IndicatieSoort)                              AS kind
    FROM cibg_addon
    WHERE TRIM(COALESCE(IndicatieNr, '')) <> ''
),
substances AS (
    SELECT code, group_concat(substance, ' | ') AS werkzameStoffen
    FROM (SELECT DISTINCT code, substance FROM pairs WHERE substance <> '' ORDER BY code, substance)
    GROUP BY code
),
atcs AS (
    SELECT code, group_concat(atc, ' | ') AS atcCodes
    FROM (SELECT DISTINCT code, atc FROM pairs WHERE atc <> '' ORDER BY code, atc)
    GROUP BY code
),
kinds AS (
    SELECT code, group_concat(kind, ' | ') AS indicatieSoorten
    FROM (SELECT DISTINCT code, kind FROM pairs WHERE kind <> '' ORDER BY code, kind)
    GROUP BY code
)
SELECT
    c.code                                  AS code,
    COALESCE(s.werkzameStoffen, '')         AS werkzameStoffen,
    COALESCE(a.atcCodes, '')                AS atcCodes,
    COALESCE(k.indicatieSoorten, '')        AS indicatieSoorten,
    (SELECT version FROM cibg_release)      AS version
FROM (SELECT DISTINCT code FROM pairs) c
LEFT JOIN substances s ON s.code = c.code
LEFT JOIN atcs a       ON a.code = c.code
LEFT JOIN kinds k      ON k.code = c.code
ORDER BY c.code;
