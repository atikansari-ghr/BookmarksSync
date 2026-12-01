---
title: Profiles and photos
summary: Only administrators change login names, full names and profile photos, for their own account and for others.
icon: id
order: 20
keywords: profile, photo, avatar, picture, full name, login name, rename, crop, admin-only
screen: /admin/users
related: admin/users, user/account-security
---

# Profiles and photos

Profile details are administrator-controlled. Regular users see a read-only profile summary, and the server refuses profile and photo changes from them.

## Your own profile

Open **Security & appearance**. Your profile card has three administrator buttons:

- **Edit profile**: change your full name and login name.
- **Change photo**: upload and crop a picture.
- **Remove photo**: go back to initials.

![An administrator's profile summary with Edit profile, Change photo and Remove photo](images/profile-admin.png)
_The administrator controls on your own profile card._

## Another account

Open **Administration → Users**, choose **Manage**, then **Edit profile**, **Change photo** (or **Add photo**) or **Remove photo**.

## Photos

1. Choose a PNG, JPEG or WebP image.
2. Drag to position it in the round frame. Use **Zoom in**, **Zoom out** or the zoom slider, and **Reset** to start again.
3. Save.

The server stores a re-encoded copy without the original file's metadata.

## Renaming a login

People use their login name to sign in, and every Floccus connection uses it as the username.

> **Warning:** If the account has browser connections, the app asks you to confirm before renaming. Afterwards, each connection must be updated with the new login name in Floccus, or it stops syncing.
