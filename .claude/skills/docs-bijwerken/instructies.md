# Updating the Docs (/docs-bijwerken)

This is how the domain knowledge from a branch ends up in `docs/`. The developer gives the decisions and reasons; you write the pages and ask what you cannot know.

First read `.agent/documentation/index.md` and `.agent/documentation/overview.md`: the rules for docs that always apply.

## Steps

1. **Collect the input.**
   - The decision log `.beslissingen/<branch>.md` (see `.agent/documentation/decision-log.md`), if it exists.
   - The diff of the branch against `origin/main`: run `git fetch origin main` first, then `git diff origin/main...HEAD`, plus uncommitted changes. Do not use the local `main`: it is often behind, and then the diff also contains other people's merged PRs.
   - The pages in `docs/` that this branch already changed: `git diff origin/main...HEAD -- docs/`. Docs written earlier in the branch may be out of date after later iterations. Compare every fact on them with the final code of the branch, and fix what no longer matches.
2. **Do the impact check** from `.agent/documentation/overview.md`. Pay extra attention to **silent assumptions** in code that the branch touches or that depends on it:
   - code that lists "everything" and filters out what does not belong, such as all tables in the staging database except those matching a pattern;
   - code that assumes a fixed naming convention or a fixed list;
   - code that assumes something always exists, or is always empty.

   A silent assumption that the change makes untrue is a finding. A silent assumption that still holds becomes a "leunt op" on the resource page, or a rule on the application page.
3. **Make a plan** and show it to the developer: which pages change, which pages are new, and whether an ADR is needed (see `.agent/documentation/adr.md`). Per page, list what changes in one line each.
4. **Ask what you cannot know**, one or two questions at a time, in Dutch. Start with the `open` entries from the log, and every `{invullen}` in an ADR or page that this branch changes: ask that question in the conversation, and write the answer into the ADR or page yourself. Typical questions:
   - **Wat:** "In de code zie ik dat X gebeurt. Is dat de bedoeling, of een fout?"
   - **Waarom:** "Waarom moet dit zo?"
   - **Wie leunt erop:** "Gebruikt iets buiten de repo deze naam, map of logcode?"
   - **Alternatieven:** "Hebben jullie ook Y overwogen? Waarom viel dat af?" Alternatives alone do not make an ADR. Check the choice against "Wanneer schrijf je een ADR?" in `docs/adr/README.md`. Does it meet those criteria? Then continue with the `/adr` interview (`.claude/skills/adr/instructies.md`), and use the log entries so you only ask what is still missing. Does it not? Then write the reason in one or two sentences on the page. In doubt? Ask the developer.

   If the developer does not know, leave `{invullen: <vraag>}`.
5. **Write the pages**, following `.agent/documentation/structure-and-content.md`, `.agent/documentation/writing-style.md` and the templates. Use the developer's words from the log and the answers.
6. **Check** with `.agent/documentation/final-review.md`.
7. **Clean up the log.** Remove every entry that is now on a page or in an ADR. What remains is still open; tell the developer.
8. **Report** the files you changed, every `{invullen}` you left, and what you could not verify.
