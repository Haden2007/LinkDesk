# LinkDesk direct connection signaling

For a Windows host reachable over public IPv6, select the single-code IPv6 invitation in the UDP Direct window. The listener runs on TCP 48108 on that host, and the invitation pins its certificate. The host refreshes ICE offers as needed and accepts one connection at a time. Use **Receive in background** to hide the window while keeping the invitation active. Mobile clients remember the code after streamer pairing and verify the paired host on reconnect.

Select **Resume the IPv6 invitation when LinkDesk opens** before generating an invitation to keep the code across app restarts. LinkDesk encrypts it for the current Windows user. With the host service running, it waits for the original IPv6 address and port to become available and resumes the existing invitation. LinkDesk listens only while the app is open. The firewall must allow the authorized peer to reach the listener. Keep the code private and use **Disconnect** or **Revoke saved invitation** to discard it.

## Shared coordination service

Windows 0.6.31 adds persistent coordinated invitations. Deploy the 0.6.31 or newer helper as the signaling service and put its HTTPS origin in the host's **Settings → Shared signaling**. The proxy must forward the entire `/linkdesk/direct/v1/` prefix, including the `fixed/` routes and the Authorization and X-LinkDesk-Round headers. Clients need outbound HTTPS to that origin and a working peer-to-peer UDP path. TCP 48108 on the host need not be reachable from the controller.

Choose a fixed IPv4 or IPv6 invitation under **Receive direct connections**. With a configured origin it produces an `LD-F-` code. Keep the resume option selected to restore the invite after restarting LinkDesk. A prior host-local `LD-R-` profile keeps its original origin and family; explicitly revoke it before creating a different invitation. The Windows controller saves the reusable invitation when opening the desktop. Each session exchanges new ICE credentials. The coordinator expires unavailable hosts after 20 seconds without a host poll. It only holds encrypted offers and answers in memory. Treat the invite as a secret.

For a privately issued HTTPS certificate, each participating helper can use `LINKDESK_SIGNAL_CA_FILE` pointing to the operator’s PEM CA. The helper still verifies the certificate and hostname. Publicly trusted HTTPS needs no CA file.

Run `LinkDeskDirect.exe signal` on a machine that can serve an HTTPS origin reachable by both peers. It listens on `127.0.0.1:48108`. Terminate HTTPS at a reverse proxy on that machine and forward only the signaling path. For example, a Caddy site can use:

```caddy
connect.example.com {
    handle /linkdesk/direct/v1/* {
        reverse_proxy 127.0.0.1:48108
    }
}
```

Launch the Windows host app with `LINKDESK_SIGNAL_URL=https://connect.example.com` in its environment. Its IPv4 and IPv6 invitation buttons generate an `LD-D-` code. Enter that code in the Windows, HarmonyOS, or Android client with the direct component. The code expires after five minutes. If a device has yet to pair with the streaming engine, complete its first-time PIN approval on the Windows host.

Newer clients exchange both IPv4 and IPv6 candidates through `LD-D-` when available, so a single invitation can establish an IPv4 path even if the IPv6 path fails. The invitation still requires both devices to reach the configured coordinator. A host-local `LD-R-` invitation still requires direct reachability to the Windows host's IPv6 listener. When either invitation establishes the encrypted LinkDesk tunnel, a first-time mobile pairing can complete without a separate Sunshine PIN. Pairing through a regular LAN address retains Sunshine PIN approval.

Android builds can include the direct component by running `android/Build-Direct.ps1` and passing its output directory as Gradle's `linkdeskDirectLibs` property. On Windows, build the Android project from a path with ASCII characters and no spaces for Android NDK compatibility.

The service holds encrypted candidate and certificate information in memory. Each code can publish one answer. Video, audio and input travel over a separate authenticated UDP link directly between the devices. The service cannot make a UDP path available if both networks prevent direct connectivity.

## Fixed invitations on Cloudflare Pages

The alternative implementation in `pages/public/_worker.js` serves the fixed-invitation protocol for Windows and mobile clients. It stores encrypted offers and answers in D1. Each registered host occupies at most one row. Requests ignore expired offers, and the next live offer replaces the old row. Only the host can publish an offer or read its answer.

1. Create a Pages project and a D1 database in the same account. Apply `pages/schema.sql` to the remote database. Set the production D1 binding name to `SIGNAL`.
2. In LinkDesk on Windows, save the project's production HTTPS origin under **Settings → Shared signaling**. Under **Receive direct connections**, generate a fixed IPv4 invitation with the resume option selected.
3. While the Windows app waits for the service, run `self-host/pages/Get-FixedMailboxId.ps1` as the same Windows user. It prints the public mailbox identifier even before the invitation appears in the app. Set the Pages text variable `HOST_IDS` to this identifier. Separate additional identifiers with spaces. Keep the complete invitation on your own devices.
4. Deploy the contents of `pages/public` with Wrangler Pages, including the Worker and production bindings. An HTTPS GET on `/healthz` should return 204. An online, idle host also has a current offer. The health check alone does not establish that a host is available.
5. Import the fixed invitation once on the controller. After successful pairing, the HarmonyOS client can retrieve fresh connection parameters on each launch. Leave LinkDesk open on Windows to receive connections. To block a host at the service, remove its public identifier from the allowlist and redeploy.
