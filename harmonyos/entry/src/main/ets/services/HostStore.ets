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

export class HostStore {
  static saveDirect(identity: string, code: string): void {
    AppStorage.setOrCreate('directReconnect', identity + ' ' + code);
  }

  static directRoute(): string[] {
    return (AppStorage.get<string>('directReconnect') ?? '').split(' ');
  }

  static load(): HostEntry[] {
    const raw: string = AppStorage.get<string>('moonHostList') ?? '[]';
    try {
      return JSON.parse(raw) as HostEntry[];
    } catch (e) {
      return [];
    }
  }

  static save(list: HostEntry[]): void {
    AppStorage.setOrCreate('moonHostList', JSON.stringify(list));
  }

  // Old versions also persisted unsolicited mDNS announcements.
  static saved(list: HostEntry[] = HostStore.load()): HostEntry[] {
    const recent = HostStore.recentAddresses();
    return list.filter((entry: HostEntry) => entry.paired || entry.manual || !!entry.pairedIdentity ||
      entry.address === entry.name || recent.includes(entry.address));
  }

  static visible(list: HostEntry[] = HostStore.load()): HostEntry[] {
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
    return (entry.paired ? 8 : 0) + (entry.online ? 4 : 0) + (entry.address === '127.0.0.2' ? 0 : 1);
  }

  private static hidden(): string[] {
    try {
      return JSON.parse(AppStorage.get<string>('hiddenLanHosts') ?? '[]') as string[];
    } catch (error) {
      return [];
    }
  }

  static isHidden(entry: HostEntry): boolean {
    const hidden = HostStore.hidden();
    return hidden.includes(entry.address) || (!!entry.pairedIdentity && hidden.includes(entry.pairedIdentity));
  }

  static reveal(entry: HostEntry): void {
    const kept = HostStore.hidden().filter((value: string) => value !== entry.address && value !== entry.pairedIdentity);
    AppStorage.setOrCreate('hiddenLanHosts', JSON.stringify(kept));
  }

  static lastAddress(): string {
    return AppStorage.get<string>('moonHost') ?? '';
  }

  static rememberAddress(address: string): void {
    const recent = HostStore.recentAddresses().filter((entry: string) => entry !== address);
    recent.unshift(address);
    AppStorage.setOrCreate('recentHosts', JSON.stringify(recent.slice(0, 12)));
    AppStorage.setOrCreate('moonHost', address);
  }

  static recentAddresses(): string[] {
    const last = HostStore.lastAddress();
    try {
      const stored = JSON.parse(AppStorage.get<string>('recentHosts') ?? '[]') as string[];
      if (stored.length > 0) {
        return stored;
      }
    } catch (error) {
    }
    return last.length > 0 ? [last] : [];
  }

  static upsert(entry: HostEntry): void {
    const list: HostEntry[] = HostStore.load();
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
    HostStore.save(list);
  }

  static remove(address: string): void {
    const list = HostStore.load();
    const identity = list.find((entry: HostEntry) => entry.address === address)?.pairedIdentity ?? '';
    if (identity && HostStore.directRoute()[0] === identity) {
      AppStorage.setOrCreate('directReconnect', '');
    }
    const removed = list.filter((entry: HostEntry) =>
      entry.address === address || (identity.length > 0 && entry.pairedIdentity === identity));
    const addresses = new Set(removed.map((entry: HostEntry) => entry.address));
    const hidden = new Set(HostStore.hidden());
    for (const endpoint of addresses) {
      if (endpoint !== '127.0.0.2') { hidden.add(endpoint); }
    }
    if (identity.length > 0) { hidden.add(identity); }
    AppStorage.setOrCreate('hiddenLanHosts', JSON.stringify(Array.from(hidden)));
    const recent = HostStore.recentAddresses().filter((entry: string) => !addresses.has(entry));
    AppStorage.setOrCreate('recentHosts', JSON.stringify(recent));
    if (addresses.has(HostStore.lastAddress())) {
      AppStorage.setOrCreate('moonHost', '');
    }
    HostStore.save(list.filter((entry: HostEntry) => !addresses.has(entry.address)));
  }
}
