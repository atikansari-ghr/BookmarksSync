---
title: Sign in, passkeys and remembered accounts
summary: Sign in with a password, a passkey or a linked account, remember your account on a trusted browser, and recover when a sign-in fails.
icon: key
order: 20
keywords: login, sign in, password, passkey, fingerprint, face, remembered, forget, oidc, google, authentik, two-step, authenticator
screen: /auth/login
related: user/account-security, user/getting-started
---

# Sign in, passkeys and remembered accounts

An administrator creates your account. You sign in with your **login name** (not your email address). The sign-in card has two tabs, **Password** and **Passkey**, and you can switch between them at any time. Use one of these:

- **Password**, optionally followed by a code from your authenticator app.
- **Passkey**, using your device's fingerprint, face or PIN. Open the **Passkey** tab and choose **Continue with passkey**.
- **Linked account**: a provider button, if your administrator enabled one and you linked it under Account security.

## Your first sign-in

- **Invitation email**: follow the link within 48 hours and choose your own password.
- **Temporary password**: sign in with it. You'll be asked to choose a new password before anything else opens.

## Remember this account on this browser

Tick **Remember this account on this browser** when you sign in on a browser only you use. Next time the sign-in page opens on the **Passkey** tab with your name and picture, and you can choose it for a quicker passkey sign-in.

> **Warning:** Anyone using the same browser profile can see a remembered name. Your password is never saved. Don't remember accounts on shared computers.

- To remove an entry, choose the **×** next to it (**Forget on this browser**).
- To sign in as someone else, open the **Password** tab.
- While a passkey sign-in is waiting, the back arrow at the top of the card cancels it.
- If a passkey sign-in fails, choose **Use your password instead**.

## Passkeys

Add a passkey under **Security & appearance → Security → Passkeys**. Each passkey can be renamed or removed. Keep at least one other way to sign in, such as your password, in case a device is lost.

## When sign-in fails

Check your login name, and remember that it isn't your email address.

Too many failed attempts from one network address block that address for a while. Wait, or ask your administrator to lift the block.
