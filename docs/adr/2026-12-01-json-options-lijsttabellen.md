---
status: Voorgesteld
datum: 2026-12-01
betrokken: DE
ticket: Azure DevOps 51105
---

# Vlakke `json_options` en een sleutel uit meerdere kolommen voor lijsttabellen

## Context

Een JSON-bron bevat vaak lijsten in lijsten. Een zorgpad (journey) heeft genummerde stappen, en per stap wordt vastgelegd wanneer die is afgerond:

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

Fenix zet elke lijst in een eigen tabel: alle stappen van alle zorgpaden in `pja_journeys_steps`. Het stapnummer is uniek binnen één zorgpad, maar niet in die tabel: zorgpad 101 en 102 hebben allebei een stap 1. Een afronding die naar "stap 1" verwijst, zegt dan niet van welk zorgpad. Er was geen config waarmee deze export correct in drie gekoppelde tabellen kwam: de stappentabel laadde niet (dubbele sleutel), of de afrondingen bleven als JSON-tekst in de stappentabel staan.

Daarnaast was de config zelf moeilijk te begrijpen:

- `children` zegt niet dat een lijst een eigen tabel wordt;
- elk niveau dieper betekent twee keer inspringen;
- `{}` ("wel een tabel, verder niets instellen") is niet af te lezen.

Het doel van de config is dat een gebruiker er zo min mogelijk over hoeft na te denken om brondata in de staging-laag te krijgen.

Beide problemen gaan over hetzelfde config-blok. Ze worden samen opgelost, zodat gebruikers maar één keer een config krijgen die niet meer werkt. Een breuk in de config is nu acceptabel: Fenix zit vroeg in de ontwikkeling, en juist nu moeten dit soort dingen worden rechtgezet.

## Beslissing

1. **`json_options` is vlak:** één regel per tabel, met het pad in de JSON als naam. `children` bestaat niet meer.

   ```yaml
   json_options:
     journeys:                    # journeys.json → pja_journeys
       primary_key_field: id
     journeys.steps:              # lijst "steps" in elk zorgpad → pja_journeys_steps
       primary_key_field: step_nr # uniek binnen één zorgpad
     journeys.steps.completions:  # lijst "completions" in elke stap → pja_journeys_steps_completions
   ```

2. **Een lijsttabel krijgt de sleutels van alle tabellen erboven.** De primaire sleutel bestaat uit die kolommen samen met het eigen `primary_key_field`. Een koppelkolom heet `<tabel>_<sleutelveld>`.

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

## Overwogen alternatieven

- **Eén sleutel die Fenix samenstelt, zoals `101|1`:** één koppelkolom per niveau en eenvoudigere joins, maar het is een waarde die niet in de bron staat. Uitgangspunt is dat Fenix geen eigen sleutels maakt. Met losse kolommen zien analisten in elke tabel direct het zorgpad-id en het stapnummer.
- **De geneste config met `children` houden:** er is geen andere configvorm geprobeerd dan de bestaande geneste vorm. Die was niet te begrijpen (zie Context).

## Gevolgen

- Joins tussen lijsttabellen gaan over meer dan één kolom (`pja_journeys_id` én `step_nr`).
- Een kleinkind (afronding) heeft direct het zorgpad-id; je hoeft niet via de stappentabel te joinen. *(volgt uit de code)*
- Een stapnummer mag in elk zorgpad voorkomen, maar binnen één zorgpad maar één keer. Komt het binnen één zorgpad twee keer voor, dan is `step_nr` geen geldige sleutel: de tabel laadt niet en de fout noemt de combinatie, zoals `(102, 1)`. *(volgt uit de code)*
- Een config met `children` stopt Fenix bij het opstarten, met de hint om elke tabel als eigen regel op te nemen. *(volgt uit de code)*
- Een lijsttabel werkt alleen als de tabel erboven ook in `json_options` staat, met een `primary_key_field`. *(volgt uit de code)*
- Een bestands- of veldnaam met een punt erin kan niet in `json_options`, omdat de punt de stappen van het pad scheidt. *(volgt uit de code)*
- Bij incrementeel laden (`luscii`) worden de oude rijen van lijsttabellen verwijderd op de sleutel van het hoogste record (het zorgpad-id), die elke lijsttabel nu heeft. *(volgt uit de code)*
- Een koppelkolom krijgt een andere naam als het sleutelveld van de tabel erboven niet `id` heet: bij `primary_key_field: treatment_id` wordt het `pja_treatments_treatment_id` in plaats van `pja_treatments_id`. *(volgt uit de code)*

## Raakt

- Fenix, staging-laag: bronnen `local`, `sftp` en `luscii` (`json_options`). Er is nog geen pagina in `docs/applications/`.
