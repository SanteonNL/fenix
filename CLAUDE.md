@AGENTS.md

# FENIX — Claude Context

## Rules

- **Config schema must stay in sync.** `fenix-config.schema.json` is generated from the config structs in `config/` (including their doc comments, which become the editor hover text). After changing a config struct, field, struct tag, or *only a field description*, run `make schema` and commit the regenerated schema in the same commit.
- Config field descriptions are written in Dutch (they are read by Dutch users) and start with "Verplicht" or "Optioneel".

## Related Repositories

### HipsETL
HipsETL is a related repository. Despite its name, it is not a single ETL pipeline. It holds many applications with different purposes, in Go, R and other languages. An ETL pipeline is one of them; analyses and the calculation of indicators are other important goals.

HipsETL does not consume the FHIR output of FENIX (yet).
