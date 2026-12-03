---
status: Voorgesteld
datum: 2026-12-03
betrokken: DE. FG, ISO en Cumuluz IBD moeten de aanpak nog beoordelen.
---

# FENIX de-identificeert elke export zelf, met een regel per veld

## Context

HIPS moet de-identificatie werkend krijgen binnen Cumuluz IBD. Data voor onderzoek mag het ziekenhuis alleen gepseudonimiseerd verlaten.

## Beslissing

FENIX de-identificeert elke export zelf, voordat die wordt weggeschreven:

- Elk vrijgegeven veld valt onder een regel uit een regelset. Een veld zonder regel stopt de export.
- Er zijn vijf acties: `none` met een verplichte reden, `hash`, `shift`, `first-of-month` en `clamp-age`.
- Hashes en datumverschuivingen gebruiken een HMAC met een geheime sleutel van het ziekenhuis en een seed per export. Binnen één export is alles consistent. Twee exports zijn niet aan elkaar te koppelen.
- Een gehashte id herschrijft elke verwijzing naar die id.
- Elke Implementation Guide levert een basisregelset. Een export kan daarvan afwijken met overrides.

De regels staan in [FENIX: de-identificatie](../applications/fenix/de-identificatie.md).

## Overwogen alternatieven

- **Een bestaande FHIR-de-identificatietool:** niet overwogen. Zo'n tool doet waarschijnlijk niet wat we nu binnen HIPS willen.

## Gevolgen

Deze gevolgen volgen uit de code:

- Een nieuw veld in een profiel of export gaat pas mee als er een regel voor is.
- Staan er vrije tekst (`text`), extensies of een `display` in een verwijzing zonder regel, dan stopt de export.
- Staat de de-identificatie aan zonder `FENIX_DEIDENT_KEY`, dan start de API-server niet.

Ook:

- FG, ISO en Cumuluz IBD moeten de aanpak nog beoordelen.
- {invullen: Welke nadelen nemen we bewust voor lief, naast de gevolgen uit de code?}

## Raakt

- [FENIX](../applications/fenix/overview.md)
- [FENIX: de-identificatie](../applications/fenix/de-identificatie.md)
- HIPS en FLARE (buiten de repo)
