# Bookius backend

Bookius owns vendor registration, secret resolution, and provider-neutral
vendor-payment application APIs. Concrete Paymentus binding, HTTP registration,
and bot-host registration are executable composition concerns. VendorBot
controllers and rendered messages live in `sneat-bots/extensions/bookius`.

This module must not import Sneat-Go, Sneat-Bots, BotsFW, Telegram, or another
product's concrete backend implementation.

## Coverage floor

The backend CI enforces a total Go test coverage floor of 45%. This is the
rounded-down post-extraction baseline (46.6%); it is non-decreasing, so future
changes may raise the floor but must not lower it.
