# The Interview (/adr)

First read `.agent/documentation/adr.md` (when an ADR is needed, and what you may fill in yourself), `docs/adr/README.md` (the agreements: naming and status) and `docs/adr/_template.md` (the structure).

1. **Choose the subject.** If the user gave one, use it. Otherwise read the diff of the branch against `origin/main` (run `git fetch origin main` first) and propose the architecture decisions you see as a numbered list. The user picks one, or names another subject. Do not start the interview before the user has chosen.
2. **Check existing ADRs.** Search `docs/adr/` for the subject, and for the names of the resources and applications the decision touches. Show the user the ADRs that the new decision may replace, with one sentence each on why. The user confirms which ADR is replaced. Then:
   - set the old ADR to `status: Vervangen door ADR <new file name>` and `datum` to today. This is the only change an accepted ADR may get;
   - give the new ADR `vervangt: <old file name>` in its header;
   - if only part of the old decision changes, the new ADR still replaces it as a whole, and briefly repeats what still holds.
3. **Collect the facts.** Draft "Beslissing" (what) and "Raakt" from the code, and show them to the user. Does the decision log (`.beslissingen/<branch>.md`) already contain decisions or reasons about this subject? Use them, and only ask what is still missing.
4. **Ask, one or two questions at a time**, in Dutch, and wait for the answer. Use these questions as a starting point:
   - Context: "Welk probleem moest dit oplossen?" "Waarom was het juist nu nodig?" "Welke eisen of beperkingen speelden mee?"
   - Alternatives: "Welke andere oplossingen hebben jullie overwogen?" "Waarom vielen die af?" "Hebben jullie ook <alternative you see> overwogen?"
   - Consequences: "Wat wordt hierdoor makkelijker?" "Welke nadelen nemen jullie bewust voor lief?" "Waar moet een collega voortaan op letten?"
   - People: "Welke teams of rollen waren bij deze beslissing betrokken?" Write roles or teams, never names of people (see "Always: Open Source" in `AGENTS.md`).
   - Ticket: "Hoort er een ticket of GitHub-issue bij? Welk nummer?"
5. **Write in the user's words.** Shorten and clarify, following `.agent/documentation/writing-style.md`, but do not add content.
6. **Save the ADR** as `docs/adr/<today as YYYY-MM-DD>-<short-name>.md`, with status `Voorgesteld`.
7. **Link it from the pages.** On every page under "Raakt", replace the content of "Waarom niet anders?" with a link to the ADR. Is there reasoning on the page that is not yet in the ADR? Move it into the ADR first, and show the user.
8. **Finish** with a list of the questions the user could not answer yet. They stay in the ADR as `{invullen}`, and a later `/adr`, `/docs-bijwerken` or `/pr-check` asks them again. Never ask the user to fill in the ADR themselves.
