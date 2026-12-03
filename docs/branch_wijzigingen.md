# Wijzigingen op `feature/pc_staging_layer_feedback`

Werklogboek van wat er op deze branch verandert en waarom, als basis voor de PR-samenvatting.
De feedbackpunten verwijzen naar [fenix_feedback.md](fenix_feedback.md).

## Punt 6: configuratie begrijpelijk maken met een JSON-schema

**Probleem:** uit het configbestand is niet af te lezen welke velden bij welk `type` horen, welke waarden zijn toegestaan of wat `{}` betekent. Verkeerde of verkeerd geplaatste velden werden stil genegeerd.

**Wijzigingen:**

| Wat | Waar | Waarom |
|---|---|---|
| Schemagenerator in een aparte Go-module | `tools/go.mod`, `tools/genschema/main.go` | De schema-library (invopop/jsonschema) is alleen een ontwikkeltool en mag geen afhankelijkheid van het Fenix-programma worden (minder libraries = minder beveiligingsrisico). Gecontroleerd: `go list -deps ./cmd/fenix` bevat geen invopop. |
| Gegenereerd schema | `fenix-config.schema.json` | Eén bron van waarheid: het schema komt uit de config-structs, dus het kan niet uit de pas lopen met de code (zolang het opnieuw gegenereerd wordt). |
| `make schema` en `//go:generate` | `Makefile`, `config/config.go` | Eén vast commando om het schema te vernieuwen, vindbaar naast de structs. |
| Nederlandse veldbeschrijvingen met voorbeeld, beginnend met "Verplicht"/"Optioneel" | `config/config.go` | Worden de hovertekst in VS Code (Red Hat YAML-extensie). Nederlands omdat de gebruikers Nederlands zijn. |
| Toegestane waarden (`enum`) en verplichte velden (`required`) als struct-tags | `config/config.go` | Editor toont keuzelijst en markeert ontbrekende of foute waarden. Standaard is een veld optioneel; alleen `jsonschema:"required"` maakt het verplicht. |
| Regels per brontype (verplichte en verboden velden) | `tools/genschema` (`fieldsBySourceType`) | `SourceConfig` is één platte struct voor alle typen; het schema markeert nu bijvoorbeeld `dir` bij een `sftp`-bron. Verhuist naar de structs zodra elk type een eigen struct krijgt (punt 9). |
| Handmatige schemabeschrijving van `json_options` | `tools/genschema` | Het veld is in Go een ongetypeerde map; de generator kan de structuur niet zien. Wordt overbodig met punt 9. |
| Schema gekoppeld via eerste regel van het voorbeeldbestand | `config/config.example.yaml` | Geen wijziging in `.vscode/settings.json` nodig. |
| `type: sqlserver` → `sqldb` | `config/config.example.yaml` | Bug op `main`: het type `sqlserver` bestaat niet, de bron werd overgeslagen. Het schema vond deze fout direct. |
| Commentaarblok van 9 regels over `json_options` verwijderd | `config/config.example.yaml` | Uitleg staat nu in de hovertekst; het blok was ook deels onjuist ("generated FK column"). |
| Strikt inlezen van de config (`KnownFields(true)`) | `config/config.go` (`decodeStrict`), `config/config_test.go` | Een onbekende of verkeerd gespelde veldnaam stopt Fenix bij het opstarten met een duidelijke fout, in plaats van stil genegeerd te worden. Controleert niet de inhoud van `json_options`, type-specifieke velden of verplichte velden; dat volgt met punt 9. |
| Regel "schema opnieuw genereren, ook bij alleen een beschrijving" | `CLAUDE.md`, `config/config.go`, `tools/genschema` | De commentaren bij de structs zijn de hovertekst; een vergeten `make schema` geeft verouderde uitleg. CI-controle volgt in punt 11. |

**Getest:** `go vet`, `go test ./config/`; het voorbeeldbestand en de DSG-template uit HipsETL zijn geldig volgens het schema; een bestand met een typfout, een verkeerd geplaatst veld en een ontbrekend verplicht veld wordt afgekeurd.

**Niet getest:** de hovertekst in VS Code zelf.

## Punt 7: `id_field` wordt `primary_key_field`, en sleutelfouten laten de tabel mislukken

**Probleem:** `id_field` is in werkelijkheid de primaire sleutel (PRIMARY KEY, upsert-sleutel én de waarde waarmee child-rijen naar hun parent verwijzen), maar de naam laat dat niet zien. Daarnaast faalden sleutelfouten stil: zonder sleutel kregen alle child-rijen `"<nil>"` als verwijzing, en dubbele sleutels lieten rijen wegvallen met alleen een logregel.

**Wijzigingen:**

| Wat | Waar | Waarom |
|---|---|---|
| `id_field` hard hernoemd naar `primary_key_field` (config, Go-veld `PrimaryKeyField`, logs) | `source/local`, `source/luscii`, `config/config.example.yaml`, `tools/genschema` | De naam zegt nu wat het veld doet. Bewust geen overgangsperiode: de oude naam geeft een fout met de hint "renamed to primary_key_field". |
| `json_options` wordt streng geparsed | `source/local/source.go` (`ParseJSONOptions`) | Onbekende opties, de oude naam en `children` zonder `primary_key_field` stoppen de bron bij het opstarten met een duidelijke fout (voorheen stil genegeerd of `"<nil>"`-koppelingen). |
| Sleutelcontrole vóór het schrijven | `source/local/loader.go` (`checkPrimaryKeys`) | Een record zonder sleutelwaarde (ontbrekend, null of leeg) of een dubbele sleutel laat de hele tabel (en zijn children) mislukken, met aantallen en voorbeeldwaarden in de fout. De bestaande tabel blijft dan ongewijzigd. Andere tabellen en bronnen laden door. |
| `id_field` per Luscii-endpoint verwijderd | `config/config.go`, `config/sources.go`, `source/luscii/source.go` | Was al verouderd; de sleutel staat in `json_options.<table>.primary_key_field`. `luscii.New()` krijgt `jsonOptions` als parameter in plaats van `IDField` per endpoint. Het commentaar dat HipsETL `New()` aanroept was onjuist: HipsETL gebruikt alleen `source/sftp`. |
| Schema: `primary_key_field` verplicht zodra `children` gevuld is | `tools/genschema`, `fenix-config.schema.json` | De editor markeert de fout al tijdens het typen. |
| Tests voor parsing en loader | `source/local/loader_test.go` | Eerste tests voor de loader: koppeling child → parent, weigeren van ontbrekende/dubbele sleutels zonder de tabel aan te tasten, en de configfouten. |
| `any` in plaats van `interface{}` in nieuwe en herschreven code | `source/local` | Leesbaarder, zelfde type. Bestaande code niet aangepast (richtlijn: geen refactor alleen voor stijl). |

**Gevolg voor HipsETL:** `config/template_fenix.config.yaml` (branch `feature/th_test_fenix_import`) en `docs/datasource_queries/PJA/README.md` gebruiken `id_field`. Bij het bijwerken van de Fenix-versie in HipsETL moeten die naar `primary_key_field`, anders stopt de PJA-bron met een fout.

**Getest:** `go vet`, `go test ./config/ ./source/local/`; schema keurt het voorbeeldbestand goed en een bestand met `id_field` en met `children` zonder sleutel af.

**Bewust niet in punt 7:** het opslagformaat van sleutels (`"111.0"`, `"1.234567e+06"`, afronding boven 16 cijfers). Dezelfde oorzaak als punt 8 en daar in één keer op te lossen. Tot die tijd gebruiken sleutelcontrole en koppeling hetzelfde formaat (`primaryKeyText`), zodat ze wel consistent zijn met elkaar.

## Punt 8: elke waarde exact als tekst opslaan, zoals in de bron

**Probleem:** staging slaat alles als tekst op (goed), maar de route naar die tekst veranderde de waarde. JSON-getallen gingen via een `float64` (`111` → `"111.0"`, `1234567` → `"1.234567e+06"`, id's boven 16 cijfers afgerond) en `sqldb`-waarden via Go's `%v` (datums als `2025-03-01 00:00:00 +0000 UTC`, GUID's en binaire kolommen als lijst getallen). Sleutel en koppelwaarde verschilden daardoor, en een gewone join vond niets.

**Wijzigingen:**

| Wat | Waar | Waarom |
|---|---|---|
| Eén functie voor waarde → tekst: `StagingText` (en `StagingValue` voor databaseparameters) | `source/value.go` | Alle bronnen, de primaire sleutel, de koppelwaarde en de CSV-uitvoer gebruiken dezelfde omzetting, dus sleutel en koppeling kunnen niet meer verschillen. Getallen zonder `.0` en zonder exponent, datums als ISO 8601, lijsten en objecten als JSON. |
| JSON inlezen met `UseNumber()` | `source/local/source.go` (`parseJSONRecords`), `models/luscii/client/client.go`, `source/stagingfiles/writer.go` | Getallen blijven exact hun oorspronkelijke cijfers (`json.Number`): geen afronding, ook niet bij het herschrijven van de hiërarchische JSON-bestanden. |
| Binaire SQL Server-kolommen via het kolomtype omzetten | `source/sqldb/source.go` (`binaryColumnValue`) | De driver geeft zowel DECIMAL als GUID/VARBINARY als bytes terug; alleen het kolomtype onderscheidt ze. GUID's zoals SQL Server ze toont (`6F9619FF-8B86-…`), binair als `0x…`. Geen nieuwe afhankelijkheid: de SQL Server-driver werd al geïmporteerd. |
| Ongebruikte `marshalValue` en `flattenObjectFields` verwijderd | `source/local/source.go` | Vervangen door `StagingText`; `flattenObjectFields` werd al nergens aangeroepen. |
| Uitleg "elke waarde als tekst, precies zoals in de bron" in de hovertekst van `staging` | `config/config.go`, `fenix-config.schema.json` | Aanbeveling 4 uit punt 8: de regel staat waar de gebruiker hem ziet. |
| Tests | `source/value_test.go`, `source/sqldb/source_test.go`, `source/local/loader_test.go` | Omzetting per type; GUID-bytevolgorde; van begin tot eind: JSON met `111`, `1234567` en `9007199254740993` geeft exact die sleutels, en een join zonder CAST vindt alle child-rijen. |

**Gevolg voor HipsETL:** waarden in staging veranderen van vorm (`"111.0"` → `"111"`, ook in gewone kolommen). De CAST-workaround in de PJA-queries (`docs/datasource_queries/PJA/README.md`) blijft werken, maar is niet meer nodig. Queries die op de oude vorm rekenen (bijvoorbeeld `LIKE '%.0'`) moeten worden nagekeken.

**Getest:** `go vet`, `go test ./source/... ./config/`.

**Niet getest:** `sqldb` tegen een echte SQL Server (de GUID-omzetting is getest met de bekende bytevolgorde uit de SQL Server-documentatie, niet met de driver zelf); Luscii tegen de echte API.

## Lijsttabellen: vlakke `json_options` en een sleutel uit meerdere kolommen

ADR: [2026-12-01-json-options-lijsttabellen](adr/2026-12-01-json-options-lijsttabellen.md). Ticket: Azure DevOps 51105.

### Het probleem

Een patiënt doorloopt een zorgpad (journey). Elk zorgpad heeft genummerde stappen, en per stap wordt vastgelegd wanneer die is afgerond. De export (`journeys.json`):

```json
[
  { "id": 101, "patient": "A", "steps": [
      { "step_nr": 1, "name": "Intakegesprek",  "completions": [{ "completed_at": "2025-01-05" }] },
      { "step_nr": 2, "name": "Operatie",       "completions": [{ "completed_at": "2025-02-10" }] } ] },
  { "id": 102, "patient": "B", "steps": [
      { "step_nr": 1, "name": "Intakegesprek",  "completions": [{ "completed_at": "2025-03-01" }] },
      { "step_nr": 2, "name": "Nacontrole",     "completions": [] } ] }
]
```

`step_nr` is uniek **binnen één zorgpad**: beide zorgpaden hebben een stap 1 en een stap 2. Alle stappen komen in één tabel `pja_journeys_steps`, dus daar is `step_nr` niet uniek.

**Vóór deze wijziging** was er geen config waarmee deze export in drie gekoppelde tabellen kwam:

```yaml
json_options:
  journeys:
    primary_key_field: id
    children:
      steps:
        primary_key_field: step_nr
        children:
          completions: {}
```

gaf `table pja_journeys_steps not loaded: primary key "step_nr" must be unique and filled in every record: 2 duplicate value(s), e.g. 1, 2`. En als het wel laadde: een afronding met `pja_journeys_steps_id = 1` zei niet of het stap 1 van zorgpad 101 of 102 was. Zonder sleutel bij `steps` bleven de afrondingen als JSON-tekst in de stappentabel staan.

Daarnaast was de config moeilijk te lezen: `children` zegt niet dat een lijst een eigen tabel wordt, elk niveau dieper is twee keer inspringen, en `{}` is niet af te lezen.

### De oplossing

**Config, ná deze wijziging:** één regel per tabel, met het pad in de JSON als naam.

```yaml
json_options:
  journeys:                    # journeys.json → pja_journeys
    primary_key_field: id
  journeys.steps:              # lijst "steps" in elk zorgpad → pja_journeys_steps
    primary_key_field: step_nr # uniek binnen één zorgpad
  journeys.steps.completions:  # lijst "completions" in elke stap → pja_journeys_steps_completions
```

**Resultaat:** elke lijsttabel krijgt de sleutels van alle tabellen erboven. De sleutel van een stap is zorgpad-id + stapnummer.

`pja_journeys_steps` (primaire sleutel: `pja_journeys_id` + `step_nr`)

| pja_journeys_id | step_nr | name |
|---|---|---|
| 101 | 1 | Intakegesprek |
| 101 | 2 | Operatie |
| 102 | 1 | Intakegesprek |
| 102 | 2 | Nacontrole |

`pja_journeys_steps_completions`

| pja_journeys_id | pja_journeys_steps_step_nr | completed_at |
|---|---|---|
| 101 | 1 | 2025-01-05 |
| 101 | 2 | 2025-02-10 |
| 102 | 1 | 2025-03-01 |

Een afronding vind je bij zijn stap met een join op beide kolommen:

```sql
SELECT c.completed_at, s.name
FROM pja_journeys_steps_completions AS c
JOIN pja_journeys_steps AS s
  ON c.pja_journeys_id = s.pja_journeys_id
 AND c.pja_journeys_steps_step_nr = s.step_nr
```

**Wat terecht een fout blijft:** zorgpad 102 met twee keer `step_nr: 1`. Dan is `step_nr` geen geldige sleutel. De stappentabel laadt niet, de bestaande tabel blijft ongewijzigd, en de log meldt `primary key "step_nr" must be filled in every record and unique per pja_journeys_id: 1 duplicate value(s), e.g. (102, 1)`.

**Een derde niveau** (zoals `journey_attribute_options` in PJA) is één regel extra: `journeys.attributes.options`. Een optie krijgt dan `pja_journeys_id` en `pja_journeys_attributes_code`.

### Wijzigingen

| Wat | Waar | Waarom |
|---|---|---|
| `json_options` vlak: één regel per tabel met pad (`journeys.steps`); `children` verwijderd | `source/local/source.go` (`ParseJSONOptions`) | Leesbaar: elke regel is één tabel, geen nesting, geen `{}`. De oude vorm geeft een fout met de hint "list each table as its own entry, for example journeys.steps". |
| Controles bij het opstarten | `source/local/source.go` | Een lijsttabel zonder regel voor de tabel erboven, of waarvan die tabel geen `primary_key_field` heeft, stopt de bron met een duidelijke fout. Ook een leeg pad (`journeys..steps`) en een bestand dat twee keer genoemd wordt (`journeys` en `Journeys`). |
| Lijsttabel krijgt de sleutelkolommen van alle tabellen erboven; primaire sleutel over meerdere kolommen | `source/local/loader.go` | Stap 1 mag in elk zorgpad voorkomen. Alleen waarden uit de bron, geen door Fenix gemaakte sleutel (optie B, `101\|1`, viel af; zie ADR). |
| Koppelkolom heet `<tabel>_<sleutelveld>` | `source/local/loader.go` (`linkColumnName`) | `pja_journeys_steps_step_nr` zegt wat erin staat; `pja_journeys_steps_id` zou analisten op het verkeerde been zetten. Bij sleutelveld `id` blijft de naam gelijk (`pja_journeys_id`). |
| Sleutelcontrole op de combinatie van kolommen | `source/local/loader.go` (`checkPrimaryKeys`) | Dubbel binnen één zorgpad is een fout; over zorgpaden heen niet. De fout noemt de combinatie, zoals `(102, 1)`. |
| Incrementeel laden: oude rijen van lijsttabellen verwijderen op de sleutel van het hoogste record | `source/local/loader.go` (`deleteReplacedRows`) | Voorheen op de sleutel van de directe ouder. Bij een stapnummer zou "verwijder de afrondingen van stap 1" ook stap 1 van andere zorgpaden raken. |
| Bestandsuitvoer van lijsttabellen volgt nu het bedoelde gedrag uit het commentaar | `source/local/loader.go` (`writeFiles`) | Zie "Gedrag veranderd" hieronder. |
| `load` opgesplitst in kleinere functies | `source/local/loader.go` | Nodig om de sleutellogica toe te voegen; de functie was ruim 160 regels. |
| Hovertekst en schema | `tools/genschema`, `fenix-config.schema.json` | Uitleg van de paden, van "uniek binnen het record erboven" en van de kolomnamen. Het schema controleert de vorm van de paden; dat de tabel erboven genoemd moet zijn, controleert Fenix bij het opstarten (niet uit te drukken in JSON-schema). |
| Voorbeeldconfig in de nieuwe vorm | `config/config.example.yaml` | |
| Tests met het zorgpadvoorbeeld (synthetische data) | `source/local/loader_test.go` | Vier stappen laden; elke afronding vindt via de join op twee kolommen de juiste stap; dubbele stap binnen één zorgpad wordt geweigerd zonder de tabel aan te tasten; derde niveau krijgt de sleutels van beide niveaus erboven; incrementeel opnieuw laden van zorgpad 101 laat 102 ongemoeid; de voorbeeldconfig wordt goedgekeurd door de parser. |

### Incrementeel laden en bestandsuitvoer: wat er veranderd is (moet in de PR-samenvatting)

Incrementeel laden (alleen `luscii`): een volgende run haalt alleen de gewijzigde records op en vervangt die in de staging-database; de rest blijft staan.

**In de staging-database:**

- **Oude rijen van lijsttabellen:** werden verwijderd op de sleutel van de directe ouder. Nu op de sleutel van het hoogste record. Voorbeeld: luscii stuurt zorgpad 101 opnieuw. Voorheen: "verwijder de afrondingen van stap 1", wat met een stapnummer als sleutel ook stap 1 van zorgpad 102 zou raken. Nu: "verwijder alle stappen en afrondingen van zorgpad 101".

**In de bestanden (`staging.files`):** de code deed iets anders dan het commentaar erboven (uit PR #21). De code volgt nu het commentaar; de maker heeft niet bevestigd dat dit de bedoeling was.

- **Lijsttabel bij volledig laden:** kreeg naast een CSV ook een eigen JSON-bestand met alleen de rijen van die lijst (bijvoorbeeld `pja_journeys_steps.json`). Nu alleen de CSV; `pja_journeys.json` bevat de stappen al, binnen elk zorgpad.
- **Lijsttabel bij incrementeel laden:** de CSV werd overschreven met alleen de rijen van de opnieuw geladen records. Voorbeeld: maandag 4 stappen (zorgpad 101 en 102), dinsdag stuurt luscii alleen 101, en de stappen van 102 verdwenen uit de CSV. Nu wordt deze CSV bij incrementeel laden niet geschreven.

**Niet opgelost, en mogelijk niet volledig:** na een incrementele run zijn alleen de database en de JSON actueel. De CSV van een lijsttabel blijft op de stand van de laatste volledige run, en de CSV van het bestand zelf krijgt een gewijzigd record er een tweede keer bij (bestond al). Het doel van `staging.files` staat nergens beschreven; uitzoeken staat op de todolijst. Ook open: incrementeel laden werkt niet als de sleutel een hash is die per run verschilt.

**Gevolg voor HipsETL:** geen, zolang HipsETL op fenix v0.3 blijft. Bij een upgrade moet `config/template_fenix.config.yaml` naar de vlakke vorm, en kunnen PJA-queries de nieuwe koppelkolommen gebruiken.

**Gevolg voor een bestaande staging-database met incrementeel geladen tabellen (luscii):** de tabellen blijven tussen runs bestaan en worden niet opnieuw aangemaakt. Lijsttabellen die eerder zijn aangemaakt, hebben nog de oude kolommen en geen primaire sleutel. Na deze update de staging-database (of die tabellen) eenmalig weggooien.

**Getest:** `go vet`, `go test ./source/... ./config/`, `make schema`.

**Niet getest:** SQL Server als staging-database. Daar mag een primaire sleutel samen maximaal 900 bytes (450 tekens) zijn; de sleutelkolommen zijn `NVARCHAR(450)` (900 bytes per kolom). SQL Server maakt de tabel wel aan, met een waarschuwing, maar een rij met lange sleutelwaarden laadt niet. Dit staat nu als waarschuwing in de hovertekst van `staging.database` (`config/config.go`). Luscii tegen de echte API.

## Lijsttabellen: lege lijsten

Voorbeeld met Luscii: een alert heeft een lijst `careActions` (wat een zorgverlener met de alert deed), ingesteld als eigen tabel:

```yaml
alerts:                 # luscii_alerts
  primary_key_field: id
alerts.careActions:     # luscii_alerts_careActions
  primary_key_field: uuid
```

**Het probleem (bij volledig laden):**

- *Geen kolom maar wel tekst:* een alert met `"careActions": []` of `null` gaf in `luscii_alerts` een kolom `careActions` met de tekst `[]` of `null`. Die kolom hoort daar niet; de care actions hebben een eigen tabel.
- *Tabel ontbreekt of is verouderd:* had in een run geen enkele alert care actions, dan werd `luscii_alerts_careActions` niet aangemaakt. Een query erop faalde. Bestond de tabel al van een eerdere run, dan bleef die met de oude rijen staan: maandag 2 care actions bij alert a1, dinsdag geen enkele, en de 2 rijen van maandag stonden er dinsdag nog.

**De oplossing:**

- Een lege lijst of `null` geeft geen kolom meer in de oudertabel.
- Bij volledig laden wordt elke ingestelde lijsttabel aangemaakt, ook zonder rijen. Een lege tabel heeft alleen de sleutelkolommen (`luscii_alerts_id`, `uuid`); de andere kolommen blijken pas uit de data.
- Staat er in een lijst iets anders dan objecten (bijvoorbeeld tekst), dan blijft dat als JSON-tekst in de oudertabel staan, met een waarschuwing in de log. De waarschuwing noemt de tabel en het veld, niet de waarde.

**Niet veranderd:**

- *Incrementeel laden:* daar blijven de oude rijen staan als de opnieuw geladen alerts geen care actions meer hebben (zie open punten). Besloten om incrementeel laden als apart onderwerp aan te pakken.
- *Dubbele koppelkolom:* Fenix zet de sleutel van de ouder altijd in een eigen koppelkolom (`pja_treatments_id`), ook als de bron hetzelfde id al meestuurt (`treatment_id` in elk PJA-attribuut). Zo blijven de twee kolommen staan. Redenen: niet elke bron stuurt zo'n veld mee (Luscii care actions hebben geen `alertId`), bij een derde niveau zou je per niveau het bronveld moeten aanwijzen, en één extra kolom met een vaste naam kost weinig.
- *Bestandsuitvoer:* een lege lijsttabel krijgt geen CSV.

**Tests** (`source/local/loader_test.go`, synthetische alerts): care actions van maandag verdwijnen als dinsdag geen alert ze heeft, en `luscii_alerts` krijgt geen kolom `careActions`; een lege tabel heeft precies de sleutelkolommen; tekst in plaats van een lijst blijft als JSON-tekst staan en geeft een waarschuwing zonder de waarde.

**Getest:** `go vet ./source/... ./config/`, `go test ./...`.

## Open punten en bevindingen

- **Luscii `json_options`:** de sleutel is daar de `table` van het endpoint, bij `local`/`sftp` de bestandsnaam. Advies: zet `primary_key_field` en `children` in het endpoint zelf, zodat er geen sleutel meer gekoppeld hoeft te worden. Hoort bij punt 9.
- **Lijst zonder items bij incrementeel laden (niet op deze branch):** stuurt Luscii alert a1 opnieuw zonder care actions, dan blijven de oude care actions van a1 staan; oude rijen worden alleen verwijderd in lijsttabellen die in deze run rijen krijgen. Bestond al. Besloten om incrementeel laden als apart onderwerp aan te pakken.
- **Opmaak:** `source/local/source.go` en `source/sqldb/source.go` waren op `main` al niet `gofmt`-schoon (dubbele lege regel); niet aangepast.
- **Bug luscii:** sleutels in `json_options` worden naar kleine letters omgezet, `endpoint.table` niet. Bij een tabelnaam met hoofdletters worden de instellingen stil genegeerd.
- **Velden voor later:** `fhir.profile`, `output.type: datalake` en `output.datalake` doen nog niets; bewust behouden, in de beschrijving gemarkeerd als "nog niet in gebruik".
- **Opruimen (andere PR):** `fenix/.claude/settings.json` bevat persoonlijke paden van een collega.
