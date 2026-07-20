# Bookius backend

Bookius owns vendor registration, secret resolution, and provider-neutral
vendor-payment application APIs. Concrete Paymentus binding, HTTP registration,
and bot-host registration are executable composition concerns. VendorBot
controllers and rendered messages live in `sneat-bots/extensions/bookius`.

This module must not import Sneat-Go, Sneat-Bots, BotsFW, Telegram, or another
product's concrete backend implementation.
