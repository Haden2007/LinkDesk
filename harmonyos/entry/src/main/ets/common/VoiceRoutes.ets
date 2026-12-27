import { VoiceDeviceLease } from './VoiceSession';

// The route adapter deliberately has no capture, unmute or call-start method.
// Selecting a device while muted must leave the native capturer closed.
export class VoiceDevice {
  key: string;
  label: string;

  constructor(key: string = '', label: string = '跟随系统') {
    this.key = key;
    this.label = label;
  }
}

export class VoiceDeviceList {
  current: VoiceDevice = new VoiceDevice();
  options: VoiceDevice[] = [];

  contains(key: string): boolean {
    return key.length > 0 && this.options.some((item: VoiceDevice) => item.key === key);
  }
}

export class VoiceRouteView {
  input: VoiceDeviceList = new VoiceDeviceList();
  output: VoiceDeviceList = new VoiceDeviceList();
  enhanced: boolean = false;
  picker: boolean = false;
  busy: boolean = false;
  notice: string = '';
}

export interface VoiceRoutePort {
  enhanced: boolean;
  read(input: boolean): VoiceDeviceList;
  select(input: boolean, key: string): Promise<void>;
  observe(changed?: () => void): void;
  preparePicker(): Promise<boolean>;
  dispose(): Promise<void>;
}

class RouteChange {
  original: string = '';
  selected: string = '';
}

export class VoiceRoutes implements VoiceDeviceLease {
  // HarmonyOS enhanced routing is app-scoped. An old selection must settle
  // and be restored before another call can apply its own selection.
  private static queue: Promise<void> = Promise.resolve();
  private port: VoiceRoutePort;
  private duplex: boolean;
  private input: RouteChange = new RouteChange();
  private output: RouteChange = new RouteChange();
  private listener?: (view: VoiceRouteView) => void;
  private closed: boolean = false;
  private busy: boolean = false;
  private picker: boolean = false;
  private notice: string = '';

  constructor(port: VoiceRoutePort, mode: number) {
    this.port = port;
    this.duplex = mode === 1;
    if (!port.enhanced && this.duplex) {
      this.busy = true;
      VoiceRoutes.queue = VoiceRoutes.queue.then(async () => {
        if (this.closed) { return; }
        try { this.picker = await this.port.preparePicker(); } catch (_) {}
        this.busy = false;
        this.refresh();
      });
    }
  }

  attach(listener: (view: VoiceRouteView) => void): void {
    if (this.closed) { return; }
    this.listener = listener;
    this.port.observe(() => this.refresh());
    this.refresh();
  }

  detach(listener: (view: VoiceRouteView) => void): void {
    if (listener !== this.listener) { return; }
    this.listener = undefined;
    this.port.observe();
  }

  private read(input: boolean): VoiceDeviceList {
    try { return this.port.read(input); } catch (_) { return new VoiceDeviceList(); }
  }

  refresh(): void {
    if (this.closed || !this.listener) { return; }
    const view = new VoiceRouteView();
    view.input = this.read(true);
    if (this.duplex) { view.output = this.read(false); }
    view.enhanced = this.port.enhanced;
    view.busy = this.busy;
    view.picker = this.picker;
    view.notice = this.notice;
    // A disappearing ArkUI panel must not interrupt app-wide route cleanup.
    try { this.listener(view); } catch (_) {}
  }

  select(input: boolean, key: string): Promise<void> {
    if (this.closed || !this.listener || !this.port.enhanced || this.busy || (!input && !this.duplex)) {
      return Promise.resolve();
    }
    this.busy = true;
    this.notice = '正在切换…';
    this.refresh();
    VoiceRoutes.queue = VoiceRoutes.queue.then(async () => {
      if (this.closed) { return; }
      this.notice = '';
      try { await this.switchDevice(input, key); } catch (_) {
        this.notice = '切换失败，请确认设备仍已连接。';
      }
      this.busy = false;
      this.refresh();
    });
    return VoiceRoutes.queue;
  }

  private async switchDevice(input: boolean, key: string): Promise<void> {
    const before = this.read(input);
    const previous = before.current.key;
    if (!before.contains(key) || !before.contains(previous)) {
      this.notice = '设备列表已变化，请重新选择。';
      return;
    }
    if (key === previous) { return; }
    const change = input ? this.input : this.output;
    if (change.selected !== previous) { change.original = previous; }
    change.selected = key;
    try {
      const applied = await this.applySelection(input, key);
      if (this.closed || applied) { return; }
    } catch (_) {
      if (this.closed) { return; }
    }
    await this.restore(input, key, previous);
    const current = this.read(input).current.key;
    if (current === previous) {
      change.selected = previous;
      this.notice = '切换未生效，已沿用原设备。';
    } else {
      this.notice = '未能切换，请检查当前设备。';
    }
  }

  private async applySelection(input: boolean, key: string): Promise<boolean> {
    await this.port.select(input, key);
    // Bluetooth can change the preferred route after the promise resolves.
    // Even on hangup, let the selection settle before restoring the old device
    // or admitting another call's request to the app-wide queue.
    for (let attempt = 0; attempt < 10; attempt++) {
      if (this.read(input).current.key === key) { return true; }
      await new Promise<void>((resolve) => { setTimeout(resolve, 35); });
    }
    return this.read(input).current.key === key;
  }

  private async restore(input: boolean, selected: string, previous: string): Promise<void> {
    if (!selected || !previous || selected === previous) { return; }
    const state = this.read(input);
    // Never overwrite a later system/user choice or select a disconnected device.
    if (state.current.key === selected && state.contains(previous)) {
      try { await this.applySelection(input, previous); } catch (_) {}
    }
  }

  close(): void {
    if (this.closed) { return; }
    this.closed = true;
    this.listener = undefined;
    this.port.observe();
    VoiceRoutes.queue = VoiceRoutes.queue.then(async () => {
      await this.restore(true, this.input.selected, this.input.original);
      await this.restore(false, this.output.selected, this.output.original);
      try { await this.port.dispose(); } catch (_) {}
    });
  }
}
