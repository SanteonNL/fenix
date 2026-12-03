---
eigenaar: DE
laatst-gecontroleerd: 03-12-2026
---

# FENIX: de-identificatie

Onderdeel van [FENIX](overview.md).

## Waarom is dit onderdeel nodig?

FENIX levert patiëntdata voor secundair gebruik: onderzoek waarvoor de data niet is verzameld. Voordat die data het ziekenhuis verlaat, moeten identificerende gegevens weg of veranderd zijn. Zonder extra gegevens die alleen het ziekenhuis heeft, mag niemand de data naar een persoon terugleiden.

Dat heet **pseudonimisering** onder de AVG. Het ziekenhuis houdt een sleutel waarmee het een patiënt kan terugvinden als dat wettelijk nodig is.

## Waarom niet anders?

Zie [ADR 2026-12-03-de-identificatie](../../adr/2026-12-03-de-identificatie.md).

## Wat doet dit onderdeel in grote lijnen?

1. FENIX haalt de data op en zet die om naar FHIR-resources.
2. FENIX filtert de resources op de zoekparameters of het `_typeFilter` van de export.
3. FENIX de-identificeert elk veld dat de export vrijgeeft, volgens een regelset.
4. FENIX schrijft de resources weg als NDJSON.

De ontvanger, zoals FLARE, krijgt alleen data die al gede-identificeerd is.

## Businessregels

### R1 · Drie lagen bepalen wat een export vrijgeeft

**Regel:** Het FHIR-profiel bepaalt welke velden ooit in een export kúnnen staan. De export-query bepaalt welke records (`params` → `_typeFilter`) en velden (`elements` → `_elements`) erin staan. De de-identificatie bepaalt alleen hoe elk gekozen veld verandert. De de-identificatie haalt nooit zelf velden weg.

**Waarom:** Elk heeft een eigen taak. Wil je een veld niet vrijgeven, laat het dan weg met `elements`. Wil je het wel vrijgeven maar onherkenbaar maken, gebruik dan een regel in de regelset, zoals `hash`.

**Voorbeeld:** `elements: "id,birthDate,gender"` voor Patient → alleen `Patient.id`, `Patient.birthDate` en `Patient.gender` gaan mee, elk volgens zijn regel.

**Als het niet past:** zie R6.

### R2 · Een standaardregelset met overrides per export

**Regel:** Elke Implementation Guide levert een standaardregelset, zoals `santeon-default` versie `0.1.0`. Een export verwijst daarnaar met `base`, en kan met `overrides` afwijken. Noemt de config geen `rulesetFile`, dan gebruikt FENIX de ingebouwde `santeon-default`. Een override werkt op pad + actie:

| Situatie | Gevolg |
| --- | --- |
| Zelfde pad en actie als een basisregel | De override vervangt de basisregel |
| `action: none` op een pad uit de basis | De basisregel geldt niet. Het veld gaat ongewijzigd mee. `exceptionReason` is verplicht |
| Nieuw pad | De override komt bovenop de basis |
| Basisregel waarvan het pad niets raakt in deze export | Geen fout. Zo werkt één basisset voor exports met verschillende `elements` |

**Waarom:** {invullen: waarom één gedeelde basisset met overrides, in plaats van een volledige regelset per export?}

**Voorbeeld:** Geboortezorg zet `clamp-age` op `minAge: 0`, `maxAge: 45` in plaats van 18–85, met `exceptionReason: "Maternity cohort; includes newborns and excludes patients over 45"`.

**Als het niet past:** `action: none` zonder `exceptionReason` is een fout in de regelset.

### R3 · Acties

**Regel:** Elke regel heeft één actie met vaste parameters:

| Actie | Parameters | Effect | Voorbeeld |
| --- | --- | --- | --- |
| `none` | `exceptionReason` | Ongewijzigd. Altijd een vastgelegde, bewuste keuze | `Observation.code` blijft gelijk |
| `hash` | `algorithm` | HMAC vervangt de waarde | `Patient.id` `12345` → een hexadecimale hash van 64 tekens |
| `shift` | `maxDays` | Datum schuift een willekeurig aantal dagen, tussen `-maxDays` en `+maxDays`, nooit 0 | `2024-03-10` met offset `+7` → `2024-03-17` |
| `first-of-month` | geen | Datum naar de eerste van de maand | `1984-07-23` → `1984-07-01` |
| `clamp-age` | `minAge`, `maxAge` | Een geboortedatum met een leeftijd buiten het bereik schuift naar de grens | leeftijd 92 met `maxAge: 85` → geboortedatum bij leeftijd 85 |

**Waarom:** `none` is nooit stil, zodat elke uitzondering een reden heeft. Codes (SNOMED CT, LOINC, UCUM) en booleans dragen geen identificerend risico.

**Als het niet past:** een regel zonder de verplichte parameters van zijn actie is een fout in de regelset. Kan een actie een waarde niet bewerken, dan stopt FENIX en levert het niets. Voorbeelden: `shift` op `2024-01-15 10:00:00` (geen FHIR-datum), of `hash` op een code zoals `Patient.gender`. De foutmelding noemt het pad, nooit de waarde.

### R4 · Vaste volgorde op één veld

**Regel:** Raken meer regels hetzelfde veld, dan gelden ze altijd in deze volgorde, los van de volgorde in de regelset: `shift` → `first-of-month` → `clamp-age`.

**Waarom:** Eerst verschuiven houdt de tijd tussen gebeurtenissen gelijk. Daarna verdwijnt de dag. Als laatste begrenst `clamp-age` de leeftijd die echt vrijkomt.

**Voorbeeld:** `Patient.birthDate` `1984-07-23`, offset `+12` → `1984-08-04` → `1984-08-01` → binnen 18–85, dus `1984-08-01`.

### R5 · Een gehashte id herschrijft elke verwijzing

**Regel:** Heeft `Patient.id` een `hash`-regel, dan krijgt elke verwijzing naar die Patient in de export dezelfde hash, hoe het veld ook heet (`Observation.subject`, `RelatedPerson.patient`). Dat geldt ook als er een andere regel op het verwijzingsveld zelf staat. Er is geen lijst van verwijzingen om bij te houden.

**Waarom:** Een id hashen en een verwijzing ernaar niet, lekt de echte id of breekt de koppeling tussen resources.

**Voorbeeld:** `Patient.id` `12345` en `Observation.subject` `Patient/12345` → `Patient.id` `<hash>` en `Observation.subject` `Patient/<hash>`.

### R6 · Elk vrijgegeven veld valt onder een regel

**Regel:** Elk veld dat de export vrijgeeft, en elk `_typeFilter`, valt onder een regel. Dat kan een regel op het pad zelf zijn, of een padexpressie zoals `**.ofType(date)`. Een regel dekt het veld en alles eronder. Dekken meer regels een veld, dan wint de meest specifieke. Ook deze delen hebben een regel nodig:

- de vrije tekst van een resource (`text`) en extensies. Die kunnen alleen met `none` mee;
- `display` en `identifier` van een verwijzing, zoals `Observation.subject.display`.

Met `_elements` geeft FENIX alleen de gevraagde en de verplichte velden vrij. Alleen die velden worden gecontroleerd; de rest valt weg.

**Waarom:** Een vergeten veld mag nooit ongewijzigd naar buiten gaan.

**Voorbeeld:** een `none`-regel op `Observation.code` dekt ook `Observation.code.coding.system`. `Patient.birthDate` wint van `**.ofType(date)`.

**Als het niet past:** FENIX past niets aan en levert niets. De fout noemt elk pad zonder regel.

### R7 · Consistent binnen een export, niet te koppelen tussen exports

**Regel:** Hashes en datumverschuivingen hangen af van een seed per export. Binnen één export krijgt dezelfde id altijd dezelfde hash, en schuiven alle datums van één patiënt hetzelfde aantal dagen. Exporteer je dezelfde patiënt twee keer, dan krijgt hij twee verschillende hashes en twee verschillende verschuivingen.

**Waarom:** Binnen een export moeten koppelingen en tijdsintervallen kloppen. Twee leveringen mogen niet op hun inhoud aan elkaar te koppelen zijn.

**Voorbeeld:** Patient `12345` in export A → hash `a1…`; in export B → hash `9f…`.

### R8 · De sleutel blijft in het ziekenhuis

**Regel:** De HMAC-sleutel (`FENIX_DEIDENT_KEY`) staat nooit in de YAML, in gegenereerde FHIR-bestanden of in Git. De run-id is niet geheim en mag mee. Terugvinden van een patiënt kan alleen met run-id, sleutel en brondata samen, binnen het ziekenhuis.

**Waarom:** Een gewone hash van een kleine set (BSN's, patiëntnummers) is terug te rekenen door kandidaten te hashen. Met een geheime sleutel kan alleen het ziekenhuis dat.

**Als het niet past:** staat de de-identificatie aan en ontbreekt `FENIX_DEIDENT_KEY`, of is hij geen geldige base64, dan start de API-server niet. Een conversie via de commandoregel schrijft dan geen output.

### R9 · Gekoppelde patiënten schuiven samen

**Regel:** Patiënten die samen moeten schuiven, zoals moeder en kind, zijn in de brondata gekoppeld via een `RelatedPerson`. Ze krijgen dezelfde datumverschuiving. Een patiënt zonder koppeling schuift los.

**Waarom:** Zo blijven intervallen tussen de dossiers van moeder en kind gelijk.

**Als het niet past:** deze regel is nog niet actief. Geen enkele bron levert nu `RelatedPerson`, dus elke patiënt schuift los.

## Overig

- **Gepland, nog niet gebouwd:** `fenix generate` maakt uit `base` + `overrides` één losse `DeidentificationRuleset.json` en een coverage-rapport per export. Nu leest FENIX de regelset bij het starten.
- Staat de de-identificatie aan, dan bewaren de findings van de datachecks alleen aantallen en paden. Er komen geen id's, waarden of resources in, want de findings ontstaan vóór de de-identificatie.
- Meer achtergrond: hoofdstuk ❻ in [fenix_architecture.md](../../fenix_architecture.md).
