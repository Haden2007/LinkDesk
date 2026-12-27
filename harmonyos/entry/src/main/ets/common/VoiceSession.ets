// Pure session logic. Only a foreground click may start a call. Permission
// dialogs and data from old calls can arrive after navigation or reconnection.
export interface VoiceBridge {
  requestVoice(mode: number): number;
  voiceState(id: number): number;
  openVoice(id: number): boolean;
  muteVoice(id: number, muted: boolean): boolean;
  endVoice(id: number): void;
}

export enum VoicePhase {
  Idle,
  Permission,
  Connecting,
  Active,
  Muted
}

// A route belongs to the call, not to the optional settings panel. Closing
// and reopening the panel must not switch the user's device mid-sentence.
export interface VoiceDeviceLease {
  close(): void;
}

export class VoiceSession {
  private bridge: VoiceBridge;
  private devices?: VoiceDeviceLease;
  private epoch: number = 0;
  private id: number = 0;
  private mode: number = 0;
  private phase: VoicePhase = VoicePhase.Idle;
  private deadline: number = 0;
  private publish: (phase: VoicePhase, mode: number, message: string) => void;

  constructor(bridge: VoiceBridge, publish: (phase: VoicePhase, mode: number, message: string) => void) {
    this.bridge = bridge;
    this.publish = publish;
  }

  private set(phase: VoicePhase, message: string = ''): void {
    this.phase = phase;
    this.publish(phase, this.mode, message);
  }

  callDevices(create: (mode: number) => VoiceDeviceLease): VoiceDeviceLease | undefined {
    if (this.phase !== VoicePhase.Active && this.phase !== VoicePhase.Muted) { return undefined; }
    if (!this.devices) { this.devices = create(this.mode); }
    return this.devices;
  }

  async request(mode: number, permitted: () => Promise<boolean>, eligible: () => boolean,
    connectTimeout: number = 8500): Promise<void> {
    if (this.phase !== VoicePhase.Idle || (mode !== 1 && mode !== 2) || !eligible()) { return; }
    this.epoch++;
    const generation = this.epoch;
    this.mode = mode;
    this.deadline = Date.now() + 60000;
    this.set(VoicePhase.Permission);
    let allowed = false;
    try { allowed = await permitted(); } catch (e) { allowed = false; }
    if (generation !== this.epoch) { return; }
    if (!eligible()) { this.stop(); return; }
    if (Date.now() >= this.deadline) { this.stop('授权等待已超时，请重新发起。'); return; }
    if (!allowed) {
      this.stop('未获得麦克风权限。可在系统设置中为 LinkDesk 开启。');
      return;
    }
    this.id = this.bridge.requestVoice(mode);
    if (this.id <= 0) {
      this.stop('请使用原生直连，并确认另一通话已结束。');
      return;
    }
    this.deadline = Date.now() + connectTimeout;
    this.set(VoicePhase.Connecting);
  }

  tick(eligible: boolean): void {
    if (this.phase === VoicePhase.Idle) { return; }
    if (!eligible) { this.stop(); return; }
    if ((this.phase === VoicePhase.Permission || this.phase === VoicePhase.Connecting) &&
        Date.now() >= this.deadline) {
      this.stop('授权等待已超时，请重新发起。');
      return;
    }
    if (this.id <= 0) { return; }
    const status = this.bridge.voiceState(this.id);
    if (status === 8 && this.phase === VoicePhase.Connecting) { return; }
    if (status === 1 && this.phase === VoicePhase.Connecting) { return; }
    if (status === 2) {
      if (this.phase === VoicePhase.Connecting) {
        if (this.bridge.openVoice(this.id)) { this.set(VoicePhase.Active); }
        else { this.stop('本机麦克风或通话设备暂不可用。'); }
      }
      return;
    }
    if (status === 3) { this.stop('电脑未授权。首次配对后请重连，或在电脑上提前允许一次。'); }
    else if (status === 7) { this.stop('对方尚不支持仅语音，请更新电脑端。'); }
    else if (status === 5) { this.stop('另一通话正在使用此连接。'); }
    else if (status === 6) { this.stop('音频设备不可用。远程麦克风需要电脑有可用的虚拟麦克风。'); }
    else if (status === 0) { this.stop('语音已结束。'); }
    else { this.stop('无法建立语音，请确认两端版本支持并检查网络。'); }
  }

  toggleMute(): void {
    if (this.phase !== VoicePhase.Active && this.phase !== VoicePhase.Muted) { return; }
    const mute = this.phase === VoicePhase.Active;
    if (this.bridge.muteVoice(this.id, mute)) {
      this.set(mute ? VoicePhase.Muted : VoicePhase.Active);
    } else {
      this.stop('无法切换麦克风，语音已结束。');
    }
  }

  stop(message: string = ''): void {
    this.epoch++;
    const devices = this.devices;
    this.devices = undefined;
    if (this.id > 0) { this.bridge.endVoice(this.id); }
    this.id = 0;
    this.mode = 0;
    this.deadline = 0;
    devices?.close();
    if (this.phase !== VoicePhase.Idle) { this.set(VoicePhase.Idle, message); }
  }
}
