---
status: Voorgesteld
datum: 2026-11-27
betrokken: {invullen: welke teams of rollen, zoals DE?}
---

# AI-assistenten en documentatie volgen dezelfde werkwijze als HipsETL

## Context

In de code ontbreekt de reden achter een keuze. Vaak is niet duidelijk of code werkt zoals bedoeld, of een bug bevat. Afhankelijkheden buiten de repository zijn onzichtbaar. Een AI-assistent heeft hetzelfde probleem: hij leest de code goed, maar weet niet wat de code moet doen.

HipsETL, een verwant project, loste dit op met een werkwijze voor AI-assistenten en een vaste structuur voor documentatie. Fenix liep daarop achter. De twee projecten lijken op elkaar, dus fenix neemt het grootste deel van die werkwijze nu over.

Fenix is open source. Alles in de repository is openbaar, ook elke gepushte branch. De werkwijze moet daar rekening mee houden.

## Beslissing

Fenix neemt de werkwijze van HipsETL over, aangepast aan fenix:

- `AGENTS.md` stuurt elke AI-assistent naar gedeelde richtlijnen voor code en documentatie in `.agent/`. Elke AI-assistent volgt deze regels, ook Copilot.
- `docs/` legt alleen vast wat niet in de code te vinden is: wie afhangt van een resource, wat een applicatie moet doen, en waarom we het zo gebouwd hebben (ADR's). Elk soort pagina heeft een template. De pagina's zelf schrijven we als iemand dat deel van fenix aanraakt.
- Tijdens een gesprek houdt de AI-assistent per branch een beslissingenlog bij in `.beslissingen/`. Die map staat niet in git. De skills `/docs-bijwerken`, `/adr` en `/pr-check` maken van het log en de wijzigingen docs, en controleren een branch voor een PR.
- De regels zeggen wat nooit in de openbare repository mag staan, zoals patiëntdata, echte configuratie, secrets, interne kennis en namen van personen. `/pr-check` controleert dit.
- Wijzigingen in de werkwijze van HipsETL voeren we ook in fenix door.

## Overwogen alternatieven

- {invullen: welke alternatieven zijn overwogen, en waarom vielen ze af?}

## Gevolgen

- {invullen: wat wordt makkelijker, en welke nadelen nemen jullie bewust voor lief?}
- De oudere pagina's in `docs/`, zoals `fenix_architecture.md`, volgen deze structuur niet. Ze worden omgezet als iemand ze aanraakt. (volgt uit `docs/README.md`)
- `/pr-check`, `/adr` en `/docs-bijwerken` werken in Claude Code. Met een andere AI-assistent geef je dezelfde instructies met de hand. (volgt uit `.claude/skills/`)

## Raakt

- [docs/README.md](../README.md)
- [docs/adr/README.md](README.md)
- `AGENTS.md`
- `.agent/`
- `.claude/skills/`
