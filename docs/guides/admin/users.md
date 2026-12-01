---
title: Users, invitations and roles
summary: Add accounts by invitation, temporary password or a set password, find accounts with filters, and suspend, reactivate or change roles.
icon: users
order: 10
keywords: users, accounts, add user, invitation, invite, temporary password, role, administrator, suspend, reactivate, pending
screen: /admin/users
tour: admin-users
related: admin/profiles, admin/notifications
---

# Users, invitations and roles

Open **Administration → Users**. The table lists every account with its role, state, usage and last sign-in. On a phone each account becomes a card.

Passwords and invitation links are never shown in this list.

![The Users table with role, state, usage, last sign-in and actions columns](images/users-desktop.png)
_Administration → Users on a desktop screen._

## Find an account

- Use **Search** to find accounts by login name, full name or email.
- Filter by role (administrator or user) and by state (active, pending or suspended).
- Long lists are split into pages. Use **Previous** and **Next** to move between them.

## Add a user

Choose **Add user**, enter a login name, then choose under **How will they sign in first?**:

- **Email invitation**: sends a single-use link valid for 48 hours. They choose their own password. The account stays **pending** until they accept.
- **Temporary password**: generates a password for you to pass on. They must change it at first sign-in. Copy it with **Copy temporary password**. It is shown only once.
- **Set password**: you choose the password now.

> **Note:** An email invitation needs working email delivery. If email isn't set up, no account is created. Set up email under **Notifications**, or use a temporary password instead.

## Manage an account

Choose **Manage** on a row. Depending on the account's state you can:

- **Edit profile**, **Change photo** or **Remove photo**. See [Profiles and photos](admin/profiles).
- **Resend invitation** or **Cancel invitation** for a pending account.
- **Issue temporary password** to let someone back in.
- **Suspend** or **Reactivate** the account. Suspending signs the person out and revokes their Floccus connections. Reactivating doesn't bring the connections back, so they create new ones.
- **Make admin** or **Remove admin**.

Every change here asks for your password again if you haven't signed in recently, and is recorded under **Activity & Traffic → Administrator changes**.

## Interface style per account

The style menu on each row sets that account's default appearance. The person's own choice under Appearance still wins.
