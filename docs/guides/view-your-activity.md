---
title: "View your activity"
description: Switch on the preview of the Activity page in your browser and see when access that you gave to agents was revoked.
---

# View your activity

The Activity page lists what happened on your account, newest first. Each entry shows what
happened, when it happened, and the names of the agents, permission sets, and services at that time.

The page is a preview. It is not complete, it is off by default, and it can change. It shows
consent grants that were revoked. Other events do not appear yet.

## Switch the page on

1. Open the web UI with `?feature.activity=on` at the end of the address. For example:

   ```text
   https://broker.example.com/delegations?feature.activity=on
   ```

2. Select **Activity** in the navigation. In a narrow window that does not show the navigation, open
   `https://broker.example.com/activity`.

The web UI removes the parameter from the address and remembers your choice.

## Switch the page off

Open the web UI with `?feature.activity=off` at the end of the address:

```text
https://broker.example.com/delegations?feature.activity=off
```

## Your choice belongs to one browser

The choice applies only to the browser profile in which you made it. In another browser or on
another device, switch the page on again. If you delete the site data of the browser, the page is
off again.

Your choice does not change what other users see in other browser profiles. If two users share one
browser profile, they share the preview setting, and each user still sees only their own activity.
Your choice also does not change which activity is recorded.

## Read older activity

The page shows the 25 newest events first. Select **Load older activity** to see more. The page shows
at most your 200 most recent events.

The page does not refresh by itself. Reload it to see new events.

## "Activity is not available."

The page needs a deployment that records activity. If you see this message, your deployment does not
offer activity. Ask the team that operates it.
