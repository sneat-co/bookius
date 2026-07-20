# Bookius

Bookius is the Sneat ecosystem booking application. It is intentionally thin:
Bookius owns booking types, public booking pages, bookings, reservations,
lifecycle state, confirmations and the public booking experience. Calendarius
owns calendars, recurring events, availability, schedules and calendar events.
Contactius owns contacts, invitees and relationship context.

This repository is the private implementation repo scaffolded from
`sneat-ext-template`. The public contract package lives separately in
`ext-bookius`, while the product idea and top-level feature spec live in
`backstage`.

The backend facade implements
`ext-bookius/backend/facade4bookius.VendorBotResolver`; cross-extension
consumers use that contract instead of importing Bookius storage models.

The Go implementation lives in [`backend/`](backend/README.md). VendorBot
controller/view delivery lives in
[`sneat-bots/extensions/bookius`](https://github.com/sneat-co/sneat-bots/tree/main/extensions/bookius).
Sneat-Go is only the composition root that binds Bookius to concrete host and
cross-extension infrastructure. The backend must not import another
extension's concrete implementation; use `ext-<id>/backend` contracts or
injected ports.

## Stack

- Nx workspace
- Angular + Ionic application shell
- Sneat extension library triad: `contract`, `internal`, `shared`
- Astro landing site under `landings/`
- Playwright smoke tests

## Layout

```text
backend/              # Go application, facade, DAL/DBO and integration logic
apps/
  bookius-app/        # Ionic app composition root
  bookius-app-e2e/    # Playwright smoke tests
libs/extensions/bookius/
  contract/           # @sneat/extension-bookius-contract tokens and DTOs
  runtime/            # Bookius runtime, routes and provideBookius()
  shared/             # routed pages and shared UI
landings/             # Bookius public landing site
```

## Current Scope

The initial scaffold includes:

- extension registration through `provideBookius()`
- authenticated app shell and Sneat Space routing
- public `/meet/:handle` booking route scaffold
- dashboard shell
- booking types scaffold
- booking management scaffold
- Small Business Space onboarding scaffold
- Bookius landing pages

The backend endpoints are placeholders for the future Bookius API:

- `bookius/booking_types_create`
- `bookius/bookings_create`

## Develop

```sh
pnpm install
pnpm exec nx build bookius-app
pnpm exec nx run-many -t lint test build
```

Landing site:

```sh
cd landings
pnpm install
pnpm build
```

## Standards

Build against:

- `sneat-specs/standards/`
- `sneat-libs/spec/features/extension-library-architecture/`

The extension follows the contract/shared/internal architecture. Consumers import
contract tokens and shared components; implementation wiring remains in
`internal`.
