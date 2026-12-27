export class HostEntry {
  name: string = '';
  address: string = '';
  paired: boolean = false;
  online: boolean = false;
  pairedIdentity: string = '';
  manual: boolean = false;

  constructor(name: string, address: string, paired: boolean, online: boolean) {
    this.name = name;
    this.address = address;
    this.paired = paired;
    this.online = online;
  }
}

PersistentStorage.persistProp('moonHostList', '[]');
PersistentStorage.persistProp('moonHost', '');
PersistentStorage.persistProp('recentHosts', '[]');
PersistentStorage.persistProp('hiddenLanHosts', '[]');
PersistentStorage.persistProp('directReconnect', '');
PersistentStorage.persistProp('streamWidth', 1280);
PersistentStorage.persistProp('streamHeight', 720);
PersistentStorage.persistProp('streamFps', 60);
PersistentStorage.persistProp('streamBitrate', 30000);
// New default for the in-session control. The previous experiment was opt-in.
PersistentStorage.persistProp('streamAutoRate', true);
PersistentStorage.persistProp('videoCodec', 0);
PersistentStorage.persistProp('showPerf', true);
PersistentStorage.persistProp('settingsDialogMode', false);
PersistentStorage.persistProp('streamPaused', false);
PersistentStorage.persistProp('devMode', false);
PersistentStorage.persistProp('diagLogging', false);
PersistentStorage.persistProp('resPreset', '');
PersistentStorage.persistProp('nativeScale', 100);
PersistentStorage.persistProp('lightIcon', true);
PersistentStorage.persistProp('lightTheme', true);
PersistentStorage.persistProp('confirmLaunch', true);
PersistentStorage.persistProp('hostAudio', true);
PersistentStorage.persistProp('nativeTouchMode', false);

const DIRECT_ADDRESS = '127.0.0.2';

// Both kinds of tunnel use the same local endpoint. A guest never replaces
// the saved host, reconnect code or history, even if the process is killed.
class GuestSession {
  host: string = '';
  last: string = '';
  recent: string[] = [];
  hidden: Set<string> = new Set<string>();
}

export class HostStore {
  private static guest?: GuestSession;

  static beginGuest(): void {
    const session = new GuestSession();
    const last = HostStore.storedAddress();
    session.last = last === DIRECT_ADDRESS ? '' : last;
    session.recent = HostStore.storedRecent().filter((address: string) => address !== DIRECT_ADDRESS);
    HostStore.guest = session;
  }

  static endGuest(): void {
    HostStore.guest = undefined;
  }

  static isGuest(): boolean {
    return HostStore.guest !== undefined;
  }

  static saveDirect(identity: string, code: string): void {
    if (HostStore.isGuest()) { return; }
    AppStorage.setOrCreate('directReconnect', identity + ' ' + code);
  }

  static directRoute(): string[] {
    if (HostStore.isGuest()) { return []; }
    return (AppStorage.get<string>('directReconnect') ?? '').split(' ');
  }

  private static storedHosts(): HostEntry[] {
    const raw: string = AppStorage.get<string>('moonHostList') ?? '[]';
    try {
      const hosts = JSON.parse(raw) as HostEntry[];
      return Array.isArray(hosts) ? hosts : [];
    } catch (e) {
      return [];
    }
  }

  // Never expose the persistent placeholder through an older list passed
  // to saved()/visible(). Like load(), the temporary host is a detached copy.
  private static sessionHosts(list: HostEntry[], includeGuest: boolean): HostEntry[] {
    const session = HostStore.guest;
    if (!session) { return list; }
    const lan = list.filter((entry: HostEntry) => entry.address !== DIRECT_ADDRESS);
    if (session.host && (includeGuest || lan.length !== list.length)) {
      lan.push(JSON.parse(session.host) as HostEntry);
    }
    return lan;
  }

  static load(): HostEntry[] {
    return HostStore.sessionHosts(HostStore.storedHosts(), true);
  }

  private static persistHosts(list: HostEntry[], previous?: HostEntry[]): void {
    const raw = JSON.stringify(list);
    if (previous === undefined || raw !== JSON.stringify(previous)) {
      AppStorage.setOrCreate('moonHostList', raw);
    }
  }

  static save(list: HostEntry[]): void {
    const session = HostStore.guest;
    if (!session) { HostStore.persistHosts(list); return; }
    // The active list can contain only the guest, only a refreshed LAN
    // subset, or both. A missing entry is not a request to forget a pairing.
    if (list.length === 0) { session.host = ''; }
    const changes = new Map<string, HostEntry>();
    for (const entry of list) {
      if (entry.address === DIRECT_ADDRESS) { session.host = JSON.stringify(entry); }
      else { changes.set(entry.address, entry); }
    }
    if (changes.size === 0) { return; }
    const stored = HostStore.storedHosts();
    const merged = stored.map((entry: HostEntry) => {
      const update = changes.get(entry.address);
      changes.delete(entry.address);
      return update ?? entry;
    });
    for (const entry of changes.values()) { merged.push(entry); }
    HostStore.persistHosts(merged, stored);
  }

  // Old versions also persisted unsolicited mDNS announcements.
  static saved(list?: HostEntry[]): HostEntry[] {
    const recent = HostStore.recentAddresses();
    const hosts = list === undefined ? HostStore.load() : HostStore.sessionHosts(list, false);
    return hosts.filter((entry: HostEntry) => entry.paired || entry.manual || !!entry.pairedIdentity ||
      entry.address === entry.name || recent.includes(entry.address));
  }

  static visible(list?: HostEntry[]): HostEntry[] {
    const devices = new Map<string, HostEntry>();
    for (const entry of HostStore.saved(list)) {
      const key = entry.pairedIdentity || entry.address;
      const current = devices.get(key);
      if (current === undefined || HostStore.rank(entry) > HostStore.rank(current)) {
        devices.set(key, entry);
      }
    }
    return Array.from(devices.values());
  }

  private static rank(entry: HostEntry): number {
    return (entry.paired ? 8 : 0) + (entry.online ? 4 : 0) + (entry.address === DIRECT_ADDRESS ? 0 : 1);
  }

  private static hidden(): string[] {
    try {
      const stored = JSON.parse(AppStorage.get<string>('hiddenLanHosts') ?? '[]') as string[];
      return Array.isArray(stored) ? stored : [];
    } catch (error) {
      return [];
    }
  }

  static isHidden(entry: HostEntry): boolean {
    const session = HostStore.guest;
    if (session && entry.address === DIRECT_ADDRESS) {
      return session.hidden.has(entry.pairedIdentity || DIRECT_ADDRESS);
    }
    const hidden = HostStore.hidden();
    return hidden.includes(entry.address) || (!!entry.pairedIdentity && hidden.includes(entry.pairedIdentity));
  }

  static reveal(entry: HostEntry): void {
    const session = HostStore.guest;
    if (session && entry.address === DIRECT_ADDRESS) {
      session.hidden.delete(entry.pairedIdentity || DIRECT_ADDRESS);
      return;
    }
    const kept = HostStore.hidden().filter((value: string) => value !== entry.address && value !== entry.pairedIdentity);
    AppStorage.setOrCreate('hiddenLanHosts', JSON.stringify(kept));
  }

  private static storedAddress(): string {
    return AppStorage.get<string>('moonHost') ?? '';
  }

  static lastAddress(): string {
    return HostStore.guest?.last ?? HostStore.storedAddress();
  }

  private static promote(recent: string[], address: string): string[] {
    const next = recent.filter((entry: string) => entry !== address);
    next.unshift(address);
    return next.slice(0, 12);
  }

  static rememberAddress(address: string): void {
    const session = HostStore.guest;
    if (session) {
      session.recent = HostStore.promote(session.recent, address);
      session.last = address;
      if (address === DIRECT_ADDRESS) { return; }
    }
    const recent = HostStore.promote(HostStore.storedRecent(), address);
    AppStorage.setOrCreate('recentHosts', JSON.stringify(recent));
    AppStorage.setOrCreate('moonHost', address);
  }

  static recentAddresses(): string[] {
    return HostStore.guest?.recent.slice() ?? HostStore.storedRecent();
  }

  private static storedRecent(): string[] {
    const last = HostStore.storedAddress();
    try {
      const stored = JSON.parse(AppStorage.get<string>('recentHosts') ?? '[]') as string[];
      if (Array.isArray(stored) && stored.length > 0) {
        return stored;
      }
    } catch (error) {
    }
    return last.length > 0 ? [last] : [];
  }

  static upsert(entry: HostEntry): void {
    const session = HostStore.guest;
    if (session && entry.address === DIRECT_ADDRESS) {
      session.host = JSON.stringify(entry);
      return;
    }
    // Remaining writes belong to the persistent profile. Keep LAN discovery
    // independent of the guest overlay on every single-host refresh.
    const list = HostStore.storedHosts();
    let found: boolean = false;
    for (let i = 0; i < list.length; i++) {
      if (list[i].address === entry.address) {
        list[i] = entry;
        found = true;
      }
    }
    if (!found) {
      list.push(entry);
    }
    HostStore.persistHosts(list);
  }

  static remove(address: string): void {
    const session = HostStore.guest;
    if (session && address === DIRECT_ADDRESS) {
      if (session.host) {
        const guest = JSON.parse(session.host) as HostEntry;
        session.hidden.add(guest.pairedIdentity || DIRECT_ADDRESS);
      }
      session.host = '';
      session.recent = session.recent.filter((entry: string) => entry !== DIRECT_ADDRESS);
      if (session.last === DIRECT_ADDRESS) { session.last = ''; }
      return;
    }
    const list = HostStore.storedHosts();
    const identity = list.find((entry: HostEntry) => entry.address === address)?.pairedIdentity ?? '';
    if (identity && HostStore.directRoute()[0] === identity) {
      AppStorage.setOrCreate('directReconnect', '');
    }
    const removed = list.filter((entry: HostEntry) =>
      (!session || entry.address !== DIRECT_ADDRESS) &&
      (entry.address === address || (identity.length > 0 && entry.pairedIdentity === identity)));
    const addresses = new Set(removed.map((entry: HostEntry) => entry.address));
    if (session) {
      session.recent = session.recent.filter((entry: string) => !addresses.has(entry));
      if (addresses.has(session.last)) { session.last = ''; }
    }
    const hidden = new Set(HostStore.hidden());
    for (const endpoint of addresses) {
      if (endpoint !== DIRECT_ADDRESS) { hidden.add(endpoint); }
    }
    // A user can remove the LAN alias of a fixed computer while visiting it.
    // Hide that address without also hiding the saved tunnel on return.
    const protectsFixed = session !== undefined && list.some((entry: HostEntry) =>
      entry.address === DIRECT_ADDRESS && entry.pairedIdentity === identity);
    if (identity.length > 0 && !protectsFixed) { hidden.add(identity); }
    AppStorage.setOrCreate('hiddenLanHosts', JSON.stringify(Array.from(hidden)));
    const recent = HostStore.storedRecent().filter((entry: string) => !addresses.has(entry));
    AppStorage.setOrCreate('recentHosts', JSON.stringify(recent));
    if (addresses.has(HostStore.storedAddress())) {
      AppStorage.setOrCreate('moonHost', '');
    }
    HostStore.persistHosts(list.filter((entry: HostEntry) => !addresses.has(entry.address)), list);
  }
}
