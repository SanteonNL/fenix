# Decision Log

During a conversation, the developer makes decisions and gives reasons that are not in the code. You keep track of them in a decision log, so the developer does not have to remember what to document. The log is the input for `/docs-bijwerken` (see `.claude/skills/docs-bijwerken/instructies.md`).

## Where

- One file per branch: `.beslissingen/<branch>.md`, with `/` in the branch name replaced by `-`. Example: `feature/pc-ai-werkwijze` → `.beslissingen/feature-pc-ai-werkwijze.md`.
- Create the file and the folder when you write the first entry.
- The folder is in `.gitignore`. The log never goes into a PR; the docs do.

## When to Write an Entry

Write an entry when the developer, in the conversation:

- **decides** between options: "fenix reads the config strictly: an unknown field is an error";
- **gives a reason**: "because a typo in a field name was silently ignored";
- **states, confirms or corrects a rule**: "a child table is named `<source>_<file>_<field>`";
- **names a dependent outside the repo**: "a pipeline outside the repo reads the staging tables by name";
- **answers a question you asked** about intent.

Do not write an entry for:

- what you inferred from the code yourself. That is a guess about intent: ask the developer, and only log the answer;
- technical details: how the code works is in the code;
- something that is already on a page in `docs/` and still correct;
- small decisions with little impact, such as moving an instruction file to another folder. Ask yourself: would a colleague later miss this on a page in `docs/` or in an ADR? If not, do not log it;
- your own suggestions that the developer has not confirmed.

## How to Write an Entry

One line per entry, in Dutch, in the developer's words. Shorten, but do not add content.

```markdown
- [beslissing] Fenix leest de config strikt: een onbekend veld geeft een fout. Anders wordt een typfout stil genegeerd. → adr
- [regel] Een child-tabel heet `<bron>_<bestand>_<veld>`, zoals `sim_journeys_steps`. → docs/applications/fenix/overview.md
- [afhankelijke] Een pipeline buiten de repo leest de tabellen in de staging-database op naam. → docs/resources/staging-database.md
- [open] Welke tabellen leest die pipeline? → docs/resources/staging-database.md
```

- Types: `beslissing`, `regel`, `reden`, `afhankelijke`, `open`.
- After the arrow: the page where it probably belongs, or `adr`.
- A later entry that contradicts an earlier one replaces it. Remove the old line, so the log always shows the current state.

## Telling the Developer

End your reply with one short line listing what you logged, such as: "Genoteerd: regel over namen van child-tabellen, afhankelijke pipeline." Then the developer can correct it right away. Do not mention the log when you logged nothing.

## What Not to Do

- Do not change pages in `docs/` after every prompt. Work in a PR is iterative: what is decided now may change in ten minutes. See "While Coding" in overview.md for when the docs are written.
- Do not ask documentation questions in the middle of coding work, unless the answer changes what you build. Log them as `open`; they are asked in `/docs-bijwerken`.
