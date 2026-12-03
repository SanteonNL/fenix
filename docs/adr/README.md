# Architecture Decision Records

Een ADR (Architecture Decision Record) legt één samenhangende beslissing vast: waarom we iets zo bouwen, en niet anders. Eén beslissing kan bestaan uit een paar keuzes die bij elkaar horen. Schrijf voor een collega die over twee jaar vraagt: "waarom is dit zo?".

ADR's in fenix schrijven we in het **Nederlands**, net als de andere pagina's in `docs/`.

> **Let op:** de AI-instructies (`.agent/documentation/adr.md`) en de skill `/adr` volgen deze afspraken en verwijzen naar dit bestand. Een wijziging hier verandert dus ook wat de AI-assistent doet. Verander het via een PR over de werkwijze.

## Wanneer schrijf je een ADR?

Een keuze krijgt een ADR als er echte alternatieven waren, en de keuze moeilijk terug te draaien is of meer dan één applicatie of resource raakt.

- Geen alternatieven, of makkelijk terug te draaien? Dan is een korte reden op de pagina genoeg.
- Geen ADR voor bugfixes, kleine implementatiekeuzes of keuzes die direct volgen uit een bestaande ADR.
- Verfijn je een beslissing waarvan de ADR nog niet in `main` staat? Pas die ADR dan aan. Staat hij al in `main`? Dan krijgt alleen een echte wijziging van de beslissing een nieuwe ADR. Een kleine aanpassing zet je op de pagina, met een korte reden.

## Een ADR schrijven

Fenix is open source, dus een ADR is openbaar. Schrijf rollen of teams (zoals DE of DA), geen namen van personen. Noem geen ziekenhuizen, interne systemen of de inrichting van het dataplatform. Zie "Always: Open Source" in `AGENTS.md`.

- **Met Claude Code:** typ `/adr <onderwerp>`, bijvoorbeeld `/adr config-schema`. Weet je het onderwerp niet zeker? Typ dan alleen `/adr`. De AI-assistent stelt onderwerpen voor op basis van je branch, en jij kiest er een of noemt een ander. Daarna stelt hij je vragen. De antwoorden komen van jou.
- **Zonder Claude Code:** kopieer `_template.md` en volg de naamgeving hieronder. De template legt uit wat er in elk onderdeel hoort.
- Op de pagina's in `docs/` staat onder "Waarom niet anders?" alleen een link naar de ADR.

## Naamgeving

- Een ADR heet `<JJJJ-MM-DD>-<korte-naam>.md`, zoals `2026-11-25-config-schema.md`.
- De datum is de dag waarop je de ADR aanmaakt. Verander die later niet, ook niet als de status verandert. Anders werken de links niet meer.
- De korte naam gebruikt kleine letters en koppeltekens. Bestaat de naam al? Kies dan een andere korte naam.
- We gebruiken een datum en geen volgnummer. Anders kiezen PR's die tegelijk openstaan hetzelfde nummer.
- Verwijs naar een ADR met de bestandsnaam zonder `.md`, zoals "ADR 2026-11-25-config-schema".
- Zet een ticket of GitHub-issue in de header (`ticket:`), niet in de naam.

## Status

- **Voorgesteld:** de ADR is geschreven, maar nog niet af. Elke nieuwe ADR begint hier.
- **Geaccepteerd:** zet je vlak voor de PR, als het team het eens is met de beslissing.
- **Vervangen door ADR <bestandsnaam>:** een latere beslissing vervangt deze.

De `datum` in de header is de dag waarop de status voor het laatst veranderde.

Een geaccepteerde ADR pas je nooit meer aan, behalve de status. Verandert de beslissing? Schrijf dan een nieuwe ADR met `vervangt: <bestandsnaam van de oude ADR>`, en zet de oude op "Vervangen door ADR <bestandsnaam van de nieuwe ADR>". Verandert maar een deel? Dan vervangt de nieuwe ADR de oude toch helemaal, en herhaalt hij kort wat nog geldt.
