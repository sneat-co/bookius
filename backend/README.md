# Bookius backend

Bookius owns vendor registration, secret resolution, and provider-neutral
vendor-payment application APIs. Concrete Paymentus binding, HTTP registration,
and bot-host registration are executable composition concerns. VendorBot
controllers and rendered messages live in `sneat-bots/extensions/bookius`.

## Extraction boundary

- `facade4bookius` owns the DALgo key and typed record envelope used to persist
  vendor records. Those types stay within Bookius's persistence boundary.
- `botapp` exports only the `ext-bookius` value contracts consumed by bot
  delivery; it never gives a bot a DALgo DB, query, session, or transaction.
- `vendorpay.Service` is a Bookius-owned port. Sneat-Go selects and binds its
  concrete cross-extension implementation in the executable composition root.
- `vendorhosting` resolves opaque secret references. Sneat-Go turns its
  resolved values into bot-framework settings and registers the profile.

This module must not import Sneat-Go, Sneat-Bots, BotsFW, Telegram, or another
product's concrete backend implementation.

## Coverage floor

The backend CI enforces a total Go test coverage floor of 47.5%. This is a
numeric post-extraction baseline measured at 47.6%; it is non-decreasing, so
future changes may raise the floor but must not lower it. The bot-application
adapter also has its own 80.0% focused coverage floor.

The same architecture and coverage checks run for every backend pull request.
