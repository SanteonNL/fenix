---
eigenaar: DE
laatst-gecontroleerd: 03-12-2026
---

# Broncache

## Gedefinieerd in

In de repo: [FENIX](../applications/fenix/overview.md) maakt de map `.cache/sources/<bron>/` aan bij een load van `nza` of `cibg`. Git negeert `/.cache/`. Daar staan ook checkouts van `git`-bronnen.

## Wat is het en waar is het afhankelijk van?

De map met de gedownloade zips van de codetabellen, zoals `addon-gs-<maand>-<jaar>.zip` van het CIBG.

## Waarom bestaat deze resource?

Farmatec houdt maar 12 maanden aan add-onlijsten online. Oudere maanden krijg je alleen op aanvraag bij het CIBG. De cache bewaart de zips. Zo kan FENIX de `cibg`-historie opnieuw opbouwen in een nieuwe staging-database.

## Wie of wat hangt van deze resource af?

- **[Staging-database](staging-database.md)**: `cibg_history` wordt bij elke load aangevuld uit de zips in de cache. Gooi je de cache weg, dan verdwijnen de maanden die Farmatec niet meer online heeft.

## Regels

- Bewaar de cache. Een oudere release die je bij het CIBG hebt opgevraagd, voeg je toe door de zip in de cache te zetten.
