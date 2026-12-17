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

Windows 0.6.78 uses a built-in HTTPS service for new fixed invitations unless configured otherwise. The controller learns the origin from the invitation. Existing invitations keep their original service. A full invitation grants access and should only be shared with trusted devices.

### Deploy your own service

1. Create a Pages project and D1 database. Apply `pages/schema.sql` and bind the database as `SIGNAL` in production.
2. To allow new hosts, set the Pages text variable `AUTO_REGISTER` to `1`. To restrict access, omit it and set `HOST_IDS` to space-separated public mailbox IDs. An empty list with registration off denies all hosts.
3. Deploy only `pages/public` including the Worker and production bindings. A GET on `/healthz` should return 204.
4. In Windows Settings → Advanced network settings save the service HTTPS origin before creating an invitation. The saved nonempty setting takes precedence over `LINKDESK_SIGNAL_URL`, followed by the built-in service. Clear and save to use the environment or built-in default.
5. In restricted mode, start a fixed invitation on each host, then run `pages/Get-FixedMailboxId.ps1` as that Windows user to obtain its ID. Update `HOST_IDS` and redeploy. In either mode verify a fresh invitation with a second client.

### Automatic registration

An owner-authenticated offer creates one temporary D1 slot. The host generates a random owner secret and sends it over HTTPS to authenticate. The Worker checks its SHA-256 mailbox ID before accepting publication, answer retrieval or deletion. It stores the ID, round, encrypted offer and answer, and expiry. The full connection code stays off the service. Host polling renews a 20-second lease. Expired rows become unreadable immediately and are removed on the next publication. Retrying the same active round preserves its answer.

The Worker limits new admissions at 64 active slots and throttles new IDs per source (16 per minute per Worker instance). Existing rounds can rotate when full. IDs in `HOST_IDS` retain reserved admission in automatic mode. Removing an ID does not block a host while registration is open. Monitor request and D1 usage. A full service returns HTTP 429, and Windows retries automatically. Network policies may still prevent a direct UDP path.

To test locally with Node and Miniflare installed, run `node registration.test.mjs` from `self-host/pages`. The tests use an isolated D1 database.
