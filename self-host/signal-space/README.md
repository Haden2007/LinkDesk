---
title: LinkDesk Fixed Signaling
sdk: docker
app_port: 7860
---

This Space exchanges encrypted connection offers and answers between previously enrolled LinkDesk devices. Video, audio and input travel directly between devices.

Build the Space from this directory and the project's `tools/p2p/signal_server.go` and `tools/p2p/hosted_signal.go`. Set `LINKDESK_SIGNAL_HOST_IDS` to the space-separated public mailbox IDs for the computers you operate. Requests to other mailboxes return HTTP 404. Store invitations and host owner tokens only on the participating devices. The `/healthz` endpoint returns HTTP 204.
