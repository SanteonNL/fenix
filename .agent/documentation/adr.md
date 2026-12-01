# Architecture Decision Records

An ADR records one coherent architecture decision: the context, the decision, the alternatives and the consequences. One decision may consist of a few choices that belong together.

ADRs live in `docs/adr/` and are written in Dutch. The agreements are in `docs/adr/README.md`: when a choice needs an ADR, naming, the statuses, and the rule that an accepted ADR is never edited. The structure of an ADR is in `docs/adr/_template.md`. Follow both; this file only adds what is specific to you as an agent. The `/adr` interview itself is in `.claude/skills/adr/instructies.md`.

## When an ADR Is Needed

Follow "Wanneer schrijf je een ADR?" in `docs/adr/README.md`. When in doubt, ask the user instead of writing an ADR.

## ADRs and Pages

- A resource or application page describes the current state. An ADR describes one decision at one moment.
- A business rule on an application page has a short reason next to it. That is not an ADR. An ADR tells the full story of a design choice: the problem, the alternatives, the trade-off and the consequences.
- A changed business rule needs an ADR only if the change itself is a decision: there were alternatives, or it has consequences such as comparability or privacy. Then the page gets the new rule, its short reason and a link to the ADR, and the ADR refers to the rule number ("wijzigt R3"). A clarification or small correction needs no ADR; its history is in git.
- Rule of thumb: if it can be tested against how the application works, it belongs on the application page. If it meets "Wanneer schrijf je een ADR?" in `docs/adr/README.md`, it needs an ADR.
- On a page, "Waarom niet anders?" contains only a link to the ADR, not the reasoning itself.

## Status

Never set `Geaccepteerd` yourself. The user sets it just before the PR, when the team agrees.

## What You May and May Not Fill In

The context, the reasons, the alternatives and the trade-offs come from people. They are not in the code.

| Section                 | You may                                                         | You may not                    |
| ----------------------- | --------------------------------------------------------------- | ------------------------------ |
| Beslissing              | Describe *what* changed, based on the code. Ask the user to confirm. | Add *why* it changed      |
| Raakt                   | List the resources and applications the change touches, from the code | —                        |
| Context                 | Write down what the user tells you                              | Infer or invent it             |
| Overwogen alternatieven | Write down what the user tells you. You may ask about an alternative you see, as a question. | Present your own alternatives as considered |
| Gevolgen                | Name facts that follow from the code, and mark them as such. Ask the user for the rest. | Invent trade-offs     |

You ask the questions; the user does not fill in the ADR. Ask about every section that comes from people in the conversation, before you save the ADR. Never save a section as `{invullen}` without asking about it first.

Only if the user does not know an answer yet, leave `{invullen: <the question>}`. Every later `/adr`, `/docs-bijwerken` or `/pr-check` on the branch asks that question again in the conversation, and writes the answer into the ADR.
