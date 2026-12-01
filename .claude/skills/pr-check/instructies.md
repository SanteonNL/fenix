# PR-check

Klaar voor een PR? Typ `/pr-check` in Claude Code. Gebruik je een andere AI-assistent, geef hem dan de opdracht hieronder.

---

De PR-check heeft twee delen. Eerst werk je de docs bij, daarna controleer je de hele branch.

**Stap 0: docs bijwerken**

Volg de stappen van `/docs-bijwerken` in `.claude/skills/docs-bijwerken/instructies.md`, ook als de developer `/docs-bijwerken` al gedraaid heeft. Zo zijn de docs bij elke PR bijgewerkt. Docs die eerder in de branch geschreven zijn, kunnen door latere wijzigingen verouderd zijn. Stel de vragen die je niet uit de code kunt halen, en laat de developer de wijzigingen goedkeuren. Is er niets bij te werken, zeg dat dan in één regel en ga door.

**Stap 1: controleren**

Controleer alle wijzigingen op deze branch ten opzichte van `origin/main`, inclusief de docs uit stap 0. Haal eerst de laatste versie op met `git fetch origin main`, en vergelijk met `git diff origin/main...HEAD`. Gebruik niet de lokale `main`: die loopt vaak achter, en dan zie je ook gemergde PR's van anderen. Pas in deze stap zelf niets aan.

**Controleer:**

1. **Code:** volgen de wijzigingen `.agent/coding/`?
   - **Mapregels:** heeft een map met een gewijzigd bestand eigen regels (zie "Folder-Specific Rules" in `.agent/coding/index.md`)? Loop dan ook die regels na.
2. **Docs:** doe de impact-check uit `.agent/documentation/overview.md` en loop de checklist in `docs/README.md` na.
3. **Domeinkennis:** staat er in de wijziging een businessregel, reden of architectuurkeuze die niet in `docs/` staat? Verzin hem niet. Zet hem bij de vragen.
   - Een architectuurkeuze zonder ADR (zie `.agent/documentation/adr.md`)? Zet bij "Te doen": "ADR schrijven met `/adr`".
   - Een ADR in deze PR met status "Voorgesteld"? Zet bij "Te doen": "Is het team akkoord? Zet de ADR dan op Geaccepteerd."
   - Staan er nog regels in het beslissingenlog `.beslissingen/<branch>.md`? Zet ze bij "Vragen": ze zijn na stap 0 nog niet verwerkt.
   - Staat er nog een `{invullen}` op een pagina of ADR die deze PR verandert? Dan kon de developer die vraag in stap 0 nog niet beantwoorden. Zet hem bij "Vragen".
   - **Stille aannames:** gaat code ervan uit dat een lijst, naamconventie of set resources vast is, en maakt deze PR dat onwaar? Bijvoorbeeld code die alleen de bekende brontypes (`local`, `sftp`, `sqldb`, `luscii`) afhandelt, terwijl deze PR een nieuw brontype toevoegt. Of een afnemer die op een tabelnaam in de staging-database leunt, terwijl deze PR de naamgeving van tabellen verandert. Dat is een bevinding, met bewijs zoals hieronder.
4. **Opruimen:** zijn er debug-code, tijdelijke instellingen of TODO's achtergebleven?
5. **Secrets:** staan er wachtwoorden, keys, SAS-tokens, connection strings of persoonlijke config in de wijziging? Altijd **[hoog]**.
6. **Gevoelige data in logs:** kan een logregel of print op welk logniveau dan ook (ook debug) iets tonen van:
   - **patiëntdata:** waarden uit bronbestanden, records of FHIR-resources, ID's, data, of een hele tabel (`log.Printf("%v", record)`, `fmt.Println`, `print(df)`, `head()`);
   - **secrets:** keys, tokens, wachtwoorden, connection strings, of een URL met SAS-token.

   Let ook op `cat`, `message`, `Write-Host`, `echo` en `set -x`. Altijd **[hoog]**.
7. **Dependencies:** voegt de branch een library of andere dependency toe, of kiest hij een andere? Kijk in `go.mod` en in andere bestanden met dependencies, zoals `requirements.txt` of `package.json`. Indirecte dependencies (`// indirect` in `go.mod`) sla je over. Doe per nieuwe dependency een klein onderzoek naar de kwaliteit:
   - **Aankondigen:** zeg eerst in één regel welke dependencies je gaat onderzoeken, en dat je daarvoor op internet zoekt. Zo weet de developer waarom je ineens gaat zoeken. Zoek alleen op de naam van de library, nooit met code of andere informatie uit de repo.
   - **Onderhoud:** datum van de laatste commit en de laatste release, en of de repository gearchiveerd of deprecated is.
   - **Gebruik:** aantal GitHub-stars, en of bekende projecten de library gebruiken.
   - **Reputatie:** openstaande security-meldingen, en wat anderen over de library zeggen, zoals bekende problemen of een aanbevolen alternatief.
   - **Licentie:** past de licentie bij een open-sourceproject?

   Zet de uitkomst per dependency onder "Dependencies" in het antwoord, met de bron van elk gegeven. Is een library gearchiveerd, deprecated of al jaren niet bijgewerkt, of heeft hij een open security-melding? Dat is een bevinding **[middel]** bij "Te doen", met een alternatief als je dat gevonden hebt. Kun je iets niet vinden, schrijf dan "onbekend". Verzin geen cijfers.
8. **Openbaar:** fenix is open source. Staat er iets in de wijziging dat volgens "Always: Open Source" in `AGENTS.md` niet openbaar mag? Kijk naar code, docs, tests, testdata, config-voorbeelden, commentaar en commitberichten. Patiëntdata en secrets zijn altijd **[hoog]**. De branch is al openbaar zodra hij gepusht is. Zet daarom bij de bevinding dat een secret vervangen moet worden, en leg de developer voor of de data uit de geschiedenis moet. Herschrijf de geschiedenis nooit zelf: dat besluit de developer, en hij voert het zelf uit of geeft je er expliciet opdracht voor. Andere interne informatie, zoals de naam van een ziekenhuis, is **[middel]**: haal hem uit het bestand, de geschiedenis hoeft niet opgeschoond.

**Bewijs:**

- Elke bevinding noemt de regel code waar hij op steunt, met `bestand:regel`.
- Een gevolg ("dus gaat X stuk", "dus verdwijnt Y") is een bevinding apart, en heeft eigen bewijs nodig. Lees de code die het gevolg zou veroorzaken, ook als die buiten de diff valt, zoals de condition van een job of de aanroeper van een functie.
- Stel je een oplossing voor, controleer dan eerst of die werkt in de context van de code. Draait de code bijvoorbeeld in een eigen proces, heet iets in de config anders dan in de code, of hangt een waarde af van een andere bron?
- Twijfel je, of steunt een bevinding op een aanname? Dan hoort hij bij "Vragen", niet bij "Te doen".

**Controle door een tweede agent:**

Laat elke bevinding van hoog en middel controleren door een aparte agent (in Claude Code: de Agent-tool), voordat je antwoordt. Geef die agent per bevinding de bewering, het bewijs en de voorgestelde oplossing. Vraag hem om de bevinding te **weerleggen**: klopt de bewering, volgt het gevolg echt uit de code, en werkt de oplossing? De agent past niets aan.

- Weerlegd: haal de bevinding weg.
- Klopt deels, of de ernst is lager: pas de bevinding en de ernst aan.
- Niet zeker: verplaats hem naar "Vragen", met wat er nog uitgezocht moet worden.

Kun je geen aparte agent starten? Doe deze controle dan zelf, als een aparte stap, nadat je alle bevindingen hebt.

**PR-beschrijving:**

Schrijf een beschrijving die de developer in de PR plakt. Een reviewer begint hiermee: hij moet de essentie van de PR zien zonder alle code en docs te lezen.

- **Wat:** groepeer de wijzigingen per onderwerp, met het onderwerp vetgedrukt. Per wijziging één regel. Noem bestanden, functies en parameters bij naam, tussen backticks.
- **Waarom:** per onderwerp het probleem en waarom deze wijziging het oplost. Noem het probleem concreet: de foutmelding, de situatie of het voorbeeld. Haal de reden uit het gesprek met de developer, het beslissingenlog, de commitberichten of `docs/`. Verzin hem niet. Weet je hem niet, zet dan `{invullen: <vraag>}`.
- Kort en in gewone taal, volgens `.agent/documentation/writing-style.md`. Herhaal geen docs: noem de pagina die deze PR verandert.
- Beschrijf wat er na de merge in `main` staat. Tijdelijke code of testcode hoort niet in de beschrijving, maar is een bevinding bij "Te doen".
- De beschrijving is openbaar. Ook hier geldt "Always: Open Source" in `AGENTS.md`.

**PR-titel:**

Stel een titel voor. De changelog van een release wordt gemaakt uit de PR-titels (zie `CONTRIBUTING.md`), dus de titel is voor wie fenix gebruikt.

- Format: `<Type>: <wijziging in het kort>`, in het Engels, zoals de bestaande titels op `main`. Bijvoorbeeld `Feature: Add go releaser`.
- **Type:** bijvoorbeeld `Feature`, `Fix` of `Docs`. Twijfel je, vraag het de developer.
- Zeg wat er voor een gebruiker verandert, niet hoe het gebouwd is.

**Antwoord in dit formaat, en niet meer dan dat:**

````markdown
## Te doen

1. [hoog] <taak in één regel> (<bestand:regel>)
2. [middel] ...
3. [laag] ...

## Vragen

- <wat je niet uit de code kunt halen>

## Dependencies

- `<library>`: laatste commit <datum>, laatste release <datum>, <aantal> stars, licentie <licentie>. <onderhouden / niet onderhouden, en wat anderen erover zeggen>. (<bronnen>)

## PR-beschrijving

```markdown
## Wat

**<onderwerp>**
- <wijziging in één regel>

## Waarom

- **<onderwerp>:** <probleem, concreet> <waarom deze wijziging het oplost>

PR-check gedraaid op <korte commit-hash>: <aantal> hoog, <aantal> middel, <aantal> laag open.
```

## PR-titel

`<Type>: <wijziging in het kort>`
````

- Sorteer "Te doen" van belangrijk naar minder belangrijk. **Hoog** betekent dat iets stuk gaat, dat er domeinkennis verloren gaat, of dat data in test of productie geraakt kan worden. **Laag** betekent dat het netjes is om te doen.
- Is er niets te doen of te vragen, of zijn er geen nieuwe dependencies? Schrijf dan "Niets." onder die kop.
- Zet onder de PR-titel één regel: hoeveel bevindingen de tweede agent heeft weggehaald, aangepast of naar "Vragen" verplaatst.
- De laatste regel van de PR-beschrijving (`PR-check gedraaid op ...`) laat de reviewer zien of de PR-check op de laatste versie gedraaid is.
- Geen uitleg en geen complimenten. De gebruiker vraagt zelf door.
