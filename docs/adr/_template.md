---
status: Voorgesteld
datum: <JJJJ-MM-DD>
betrokken: <teams of rollen die de beslissing namen, zoals DA, DE; geen namen van personen of ziekenhuizen>
ticket: <nummer van het ticket of GitHub-issue, als dat er is; anders deze regel weghalen>
vervangt: <bestandsnaam van de ADR die deze vervangt, zonder .md; anders deze regel weghalen>
---

<!--
Kopieer dit bestand naar docs/adr/<JJJJ-MM-DD>-<korte-naam>.md, zoals 2026-11-25-config-schema.md.
Wanneer je een ADR schrijft, de naamgeving en de statussen staan in README.md in deze map.

Laat een AI-assistent geen context, alternatieven of gevolgen verzinnen. Die komen van mensen.
Gebruik /adr in Claude Code: dan stelt de assistent je gerichte vragen.

Haal deze commentaarblokken weg als je klaar bent.
-->

# {De beslissing in een paar woorden}

## Context

<!--
Welk probleem moesten we oplossen? Waarom juist toen? Welke eisen of beperkingen speelden mee?

Voorbeeld:
Een typfout in een veldnaam in de config werd stil genegeerd. Fenix draaide dan met de
standaardwaarde, en niemand merkte het.
-->

## Beslissing

<!--
Wat hebben we besloten? Eén tot drie zinnen, actief geschreven.

Voorbeeld:
Fenix leest de config strikt: een onbekend veld is een fout. Een JSON-schema beschrijft alle velden.
-->

## Overwogen alternatieven

<!--
Elk alternatief dat echt op tafel lag, met de reden waarom we het niet kozen.
Was er geen alternatief? Schrijf dat dan op, met de reden.

Voorbeeld:
- **Onbekende velden negeren met een waarschuwing:** een waarschuwing raakt zoek tussen de andere logregels.
-->

- **{alternatief}:** {waarom niet}

## Gevolgen

<!--
Wat wordt makkelijker, wat wordt moeilijker, en waar moet je voortaan op letten?
Noem ook de nadelen die we bewust accepteren.

Voorbeeld:
- Een typfout valt direct op als een run start.
- Wie een veld toevoegt, moet ook het schema bijwerken.
- Een gebruiker die eigen velden in de config zet, krijgt een fout.
-->

- {gevolg}

## Raakt

<!--
Links naar de pagina's van de resources en applicaties waar deze beslissing over gaat.
Zet op die pagina's onder "Waarom niet anders?" een link terug naar deze ADR.

Voorbeeld:
- [Fenix](../applications/fenix/overview.md)
-->

- [{Naam}](../resources/{bestand}.md)
