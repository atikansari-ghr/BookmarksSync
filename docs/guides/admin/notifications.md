---
title: Email, Telegram and administrator alerts
summary: Set up SMTP and a Telegram bot, send tests, and choose which alerts reach administrators and the operational recipients.
icon: bell
order: 40
keywords: notifications, smtp, email, telegram, bot, alerts, operational recipients, test, delivery
screen: /admin/notifications
related: user/notifications, admin/users, admin/backups
---

# Email, Telegram and administrator alerts

Open **Administration → Notifications**. Both providers are optional.

## Email & Telegram

- **Email (SMTP)**: enter the host, port, sender address and TLS mode (implicit TLS or STARTTLS). The username and password are optional only if your mail server allows that. Certificate checks are always on.
- **Telegram**: paste the bot token from Telegram's BotFather.

Choose **Save notification settings**, then **Send email test** or **Send Telegram test**.

> **Note:** Blank secret fields keep the saved value. **Clear SMTP settings** and **Clear Telegram settings** remove them. Saving and testing ask for your password again if you haven't signed in recently.

Email delivery is also what sends account invitations.

## Administrator alerts

The **Administrator alerts** tab sets, for each alert type:

- whether it is on;
- whether people get it in the app, by email or by Telegram by default;
- whether it also goes to the **Operational recipients**.

It also shows delivery counts for the last 30 days: sent, waiting, failed and skipped. Recipients and message text are never shown.

Alert messages are built from fixed templates. They never include passwords, bookmark titles, addresses or notes.
