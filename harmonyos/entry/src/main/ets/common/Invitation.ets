// The QR and text entry paths share the exact wire-format credential.
// Never interpret arbitrary URLs, bare hostnames or manual offer/answer codes as QR invites.
export function singleInvitation(value: string): string {
  if (value.length > 1024) { return ''; }
  const code = value.replace(/[\s\u200B\uFEFF]/g, '');
  if (code.length > 512) { return ''; }
  // Ephemeral iroh code. Rust checks the checksum, peers and relay allowlist.
  if (/^LD-I1-[A-Za-z0-9_-]{82,506}$/.test(code)) { return code; }
  // 18-byte secret, encoded HTTPS origin, optional SHA-256 certificate pin or fixed slot.
  // The native parser additionally checks canonical base64 and validates the origin.
  if (/^LD-[FR]-[A-Za-z0-9_-]{24}\.[A-Za-z0-9_-]{12,}\.[A-Za-z0-9_-]{43}$/.test(code) ||
    /^LD-D-[A-Za-z0-9_-]{24}\.[A-Za-z0-9_-]{12,}(\.[A-Za-z0-9_-]{43})?$/.test(code)) {
    return code;
  }
  return '';
}
