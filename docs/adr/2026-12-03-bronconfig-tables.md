---
status: Voorgesteld
datum: 2026-12-03
betrokken: DE
ticket: Azure DevOps 51105
---

# Bronconfig met één blok `tables`, en een sleutel uit meerdere kolommen voor lijsttabellen

## Context

**Lijsten in lijsten.** Een JSON-bron bevat vaak lijsten in lijsten. Een hypothetisch voorbeeld zorgpad (journey) heeft genummerde stappen, en per stap wordt vastgelegd wanneer die is afgerond:

```json
[
  { "id": 101, "steps": [
      { "step_nr": 1, "name": "Intakegesprek", "completions": [{ "completed_at": "2025-01-05" }] },
      { "step_nr": 2, "name": "Operatie",      "completions": [{ "completed_at": "2025-02-10" }] } ] },
  { "id": 102, "steps": [
      { "step_nr": 1, "name": "Intakegesprek", "completions": [{ "completed_at": "2025-03-01" }] },
      { "step_nr": 2, "name": "Nacontrole",    "completions": [] } ] }
]
```

Fenix zet een lijst in een eigen tabel: alle stappen van alle zorgpaden in `pja_journeys_steps`. Het stapnummer is uniek binnen één zorgpad, maar niet in die tabel: zorgpad 101 en 102 hebben allebei een stap 1. Een afronding die naar "stap 1" verwijst, zegt dan niet van welk zorgpad. Er was geen config waarmee deze export correct in drie gekoppelde tabellen kwam.

**De config was lastig te lezen**:

- `json_options` zegt niet wat het doet. Het stelde een sleutel in en maakte tabellen van lijsten, voor elke bron hetzelfde, maar dat was niet te zien.
- Waar een tabel vandaan kwam, stond op een andere plek dan de opties. Bij `local` maakte elk bestand in de map een tabel, ook zonder regel in de config; bij `luscii` maakte een endpoint een tabel, en moest je dezelfde naam onder `json_options` nog eens typen. Een typefout werd stil genegeerd.
- `children` zegt niet dat een lijst een eigen tabel wordt; elk niveau dieper betekent twee keer inspringen; `{}` is niet af te lezen.
- `type: luscii` noemt een applicatie, geen soort bron. Wie Luscii niet kent, weet niet dat het een API is. De gebruiker moest ook technische details invullen (`base_url`, `since_param`) die Fenix zelf kan weten.

**Uitgangspunten voor de config** (Pepijn, 03-12-2026):

- De config leest als een interview: stap voor stap, niet alles tegelijk. Er komt een UI die de config aanmaakt, maar ervaren gebruikers schrijven hem ook direct, dus het bestand moet zonder UI te lezen zijn.
- In de config is te zien wanneer je tabellen aanmaakt.
- Expliciet boven impliciet: je weet precies wat er door Fenix gaat, zonder de techniek achter de schermen te kennen. Iets meer invulwerk is dat waard.
- Wat Fenix voor een bekende applicatie zelf kan weten, vult Fenix in.

Een breuk in de config is nu acceptabel: Fenix zit vroeg in de ontwikkeling, en juist nu moeten dit soort dingen worden rechtgezet. Alles gaat in één breuk, zodat gebruikers maar één keer hun config hoeven aan te passen. HipsETL blijft op fenix v0.3 en merkt hier niets van.

## Beslissing

1. **Eén blok `tables` per bron**, vlak: één regel per tabel, met per tabel waar de data vandaan komt. Het vervangt `json_options`, `endpoints` en `delimiter` op bronniveau.

   ```yaml
   sources:
     luscii:
       type: api
       application: luscii          # Fenix weet hoe de Luscii-API werkt
       api_key: ${LUSCII_API_KEY}
       tables:
         luscii_alerts:
           endpoint: /v1/alerts
           primary_key: id
         luscii_alerts.careActions: # lijst in elke alert -> tabel luscii_alerts_careActions
           primary_key: uuid

     pja:
       type: local_files
       dir: data/pja
       tables:
         pja_journeys:
           file: journeys.json
           primary_key: id
         pja_journeys.steps:        # lijst in elk zorgpad -> tabel pja_journeys_steps
           primary_key: step_nr     # uniek binnen één zorgpad
         pja_treatments:
           file: treatments.csv
           delimiter: ";"
   ```

   - Een naam zonder punt is een tabel uit één bestand (`file`) of één endpoint (`endpoint`). Een naam met een punt is een tabel uit een lijst in elk record van de tabel vóór de punt; de data komt uit dezelfde bron, dus zo'n regel heeft geen `file` of `endpoint`.
   - Alleen wat in `tables` staat, wordt geladen. Een bestand in de map zonder regel wordt niet geladen; de log meldt het.
   - De naam is precies de tabelnaam in de database (een punt wordt `_`), zonder voorvoegsel van Fenix, en komt over alle bronnen maar één keer voor.
   - Het formaat van een bestand volgt uit de extensie (`.csv` of `.json`); `delimiter` staat bij het CSV-bestand.
   - `primary_key` (was `primary_key_field`) werkt voor elk bestand, ook CSV.

2. **Types die zeggen wat ze zijn:** `local_files`, `sftp_files`, `api` en `sqldb`. Bij `api` kies je met `application` de applicatie; Fenix kent het adres, het inloggen en het bladeren door pagina's. Nu is Luscii de enige applicatie.

3. **Eén endpoint vult één tabel, en één bestand vult één tabel.** Twee endpoints in één tabel kan niet; voeg ze samen in de stap na staging.

4. **Een lijsttabel krijgt de sleutels van alle tabellen erboven.** De primaire sleutel bestaat uit die kolommen samen met de eigen `primary_key`. Een koppelkolom heet `<tabel>_<sleutelveld>`.

   `pja_journeys_steps` (sleutel: `pja_journeys_id` + `step_nr`)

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

5. **Geen instelling voor incrementeel laden.** `since_param` en `end_param` vervallen; elke bron laadt volledig. Incrementeel laden wordt apart opnieuw ontworpen, aan de hand van een bestaande standaard.

## Overwogen alternatieven

- **Vlakke `json_options` naast `endpoints` (de eerste versie op deze branch):** loste `children` op, maar de tabelnaam stond nog op twee plekken, het woord "json" bleef verwarren en bestanden werden nog impliciet geladen. Vervangen door `tables`.
- **De geneste config met `children` houden:** was niet te begrijpen (zie Context).
- **Elk bestand in de map automatisch laden (zoals voorheen):** minder invulwerk, maar een vergeten of verkeerd bestand komt ongemerkt in de staging-database, en je moet weten hoe Fenix bestandsnamen omzet om te zien welke tabellen er zijn. Afgewezen: expliciet gaat voor.
- **Het formaat als eigen veld (`format: csv`):** explicieter, maar het formaat staat dan twee keer in de config, en `file: notes.csv` met `format: json` kan tegenstrijdig zijn. Afgewezen: de extensie is zichtbaar genoeg.
- **Automatisch de bronnaam voor de tabelnaam (`pja_` + bestandsnaam):** minder typwerk, maar dan is de tabelnaam niet af te lezen uit de config. Afgewezen.
- **Twee endpoints in één tabel:** voor nu niet ondersteund. Er is geen principiële reden om het nooit toe te staan; er is nu geen use-case, en één endpoint per tabel houdt de config eenvoudig en expliciet. Opnieuw bekijken bij een echte use-case, bijvoorbeeld dezelfde soort data verspreid over endpoints (alerts per groep: `/v1/groups/{id}/alerts`). Wat er dan geregeld moet worden:
  - *Vorm:* de endpoints moeten records met dezelfde velden geven; anders krijgt de tabel kolommen die voor een deel van de rijen altijd leeg zijn.
  - *Sleutels:* hetzelfde id uit twee endpoints botst op de primaire sleutel. Kiezen: is dat een fout, of hetzelfde record?
  - *Herkomst:* in één tabel zie je niet meer uit welk endpoint een rij komt, tenzij Fenix daar een kolom voor toevoegt.
  - *Laden:* nu gooit Fenix bij volledig laden de tabel per endpoint weg, dus het tweede endpoint zou de data van het eerste wissen. Dat is in de code op te lossen.

  Tot die tijd: samenvoegen in de stap na staging (met een `UNION`), waar zichtbaar blijft welke rij waar vandaan komt.
- **Eén sleutel die Fenix samenstelt, zoals `101|1`:** één koppelkolom per niveau en eenvoudigere joins, maar het is een waarde die niet in de bron staat. Uitgangspunt is dat Fenix geen eigen sleutels maakt.

## Gevolgen

- Elke bestaande config met `json_options`, `endpoints`, `delimiter` op bronniveau of de types `local`, `sftp` en `luscii` werkt niet meer. Fenix stopt bij het opstarten en noemt per veld de nieuwe vorm. *(volgt uit de code)*
- Alle bestanden en tabellen moeten in de config staan. Bij een map met veel CSV-bestanden is dat meer invulwerk.
- Een tabel die eerst automatisch ontstond, heet nu zoals je hem noemt. Wie de oude namen wil houden (zoals `pja_journeys`), schrijft die op.
- Luscii laadt elke run volledig. Of dat bij grote aantallen te lang duurt, is niet gemeten.
- Joins tussen lijsttabellen gaan over meer dan één kolom (`pja_journeys_id` én `step_nr`). Een kleinkind (afronding) heeft direct het zorgpad-id. *(volgt uit de code)*
- Een stapnummer mag in elk zorgpad voorkomen, maar binnen één zorgpad maar één keer; anders laadt de tabel niet en noemt de fout de combinatie, zoals `(102, 1)`. *(volgt uit de code)*
- Een tabel- of veldnaam met een punt erin kan niet in `tables`, omdat de punt een tabel van een lijst scheidt. *(volgt uit de code)*
- Bij een CSV-tabel staan de kolommen nu op alfabetische volgorde, net als bij JSON, in plaats van de volgorde in het bestand. *(volgt uit de code)*

## Raakt

- Fenix: config (`config/config.go`, `fenix-config.schema.json`, `config/config.example.yaml`) en de bronnen `local_files`, `sftp_files` en `api` (`source/local`, `source/sftp`, `source/luscii`). Er is nog geen pagina in `docs/applications/`.
- `sqldb` valt buiten deze beslissing; die maakt tabellen uit SQL-bestanden.
