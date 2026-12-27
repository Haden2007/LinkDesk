import moonbridge from 'libmoonbridge.so';
import { VoiceBridge } from '../common/VoiceSession';

export class BridgeEventItem {
  id: number;
  type: string;
  payload: string;
  time: string;

  constructor(id: number, type: string, payload: string) {
    this.id = id;
    this.type = type;
    this.payload = payload;
    const now = new Date();
    this.time = now.toTimeString().substring(0, 8);
  }
}

export interface MoonBridgeHostProbe {
  host: string;
  tcp47984Ms: number;
  tcp47989Ms: number;
  tcp48010Ms: number;
  tlsMs: number;
  httpOk: boolean;
  serverinfo: string;
}

export class MoonBridgeService implements VoiceBridge {
  static readonly DIRECT_HOST: string = '127.0.0.2';
  private static instance: MoonBridgeService | null = null;
  private initialized: boolean = false;
  private logDir: string = '';

  // Owned by the device page. Only the existing process can resume a tunnel.
  resumeTunnel: ((identity: string, reset: boolean) => boolean) | undefined = undefined;
  directGeneration: number = 0;
  directIroh: boolean = false;
  // Navigation receives no invitation in its URL or saved router state.
  pendingTalk: string = '';

  startTalkOnly(code: string, pairedIdentity: string): number {
    return moonbridge.directTalkStart(code, pairedIdentity);
  }

  directStart(code: string, temporary: boolean = false): number {
    const result = moonbridge.directStart(code, temporary);
    if (result === 0) {
      this.directGeneration++;
      this.directIroh = code.startsWith('LD-I1-');
    }
    return result;
  }

  probeFixedInvitation(code: string): Promise<number> {
    return moonbridge.probeFixedInvitation(code);
  }

  resetSignalNetwork(): void {
    moonbridge.resetSignalNetwork();
  }

  fixedOrigin(code: string): string {
    return moonbridge.fixedOrigin(code);
  }

  directPoll(): string {
    return moonbridge.directPoll();
  }

  requestVoice(mode: number): number {
    return moonbridge.directVoice(1, mode);
  }

  voiceState(id: number): number {
    return moonbridge.directVoice(2, id);
  }

  openVoice(id: number): boolean {
    return moonbridge.directVoice(3, id) === 1;
  }

  muteVoice(id: number, muted: boolean): boolean {
    return moonbridge.directVoice(4, id, muted ? 1 : 0) === 1;
  }

  endVoice(id: number): void {
    moonbridge.directVoice(5, id);
  }

  directStop(): void {
    this.directGeneration++;
    this.directIroh = false;
    moonbridge.directStop();
  }

  directFileStart(upload: boolean, path: string): number {
    return moonbridge.directFileStart(upload ? 1 : 0, path);
  }

  directFilePoll(): string {
    return moonbridge.directFilePoll();
  }

  directFileCancel(): void {
    moonbridge.directFileCancel();
  }

  directRttMs(): number {
    return moonbridge.directRttMs();
  }

  static get(): MoonBridgeService {
    if (MoonBridgeService.instance === null) {
      MoonBridgeService.instance = new MoonBridgeService();
    }
    return MoonBridgeService.instance;
  }

  ensureInit(filesDir: string): void {
    if (this.initialized) {
      return;
    }
    this.logDir = filesDir + '/diag';
    moonbridge.init();
    moonbridge.setLogDir(this.logDir);
    this.initialized = true;
  }

  getLogPath(): string {
    return moonbridge.getLogPath();
  }

  setSurfaceId(surfaceId: string): void {
    moonbridge.setSurfaceId(surfaceId);
  }

  markStreamPaused(paused: boolean): void {
    moonbridge.markStreamPaused(paused ? 1 : 0);
  }

  isStreamPaused(): boolean {
    return moonbridge.isStreamPaused() === 1;
  }

  getVersion(): string {
    return moonbridge.getVersion();
  }

  getBuildInfo(): string {
    return moonbridge.getBuildInfo();
  }

  setEventCallback(callback: (type: string, payload: string) => void): void {
    moonbridge.setEventCallback(callback);
  }

  clearEventCallback(): void {
    moonbridge.clearEventCallback();
  }

  async probeHost(host: string, timeoutMs: number): Promise<string> {
    return moonbridge.probeHost(host, timeoutMs);
  }

  async testConnectivity(host: string, timeoutMs: number): Promise<number> {
    return moonbridge.testConnectivity(host, timeoutMs);
  }

  setDisplayTiming(frameNs: number, nextFrameNs: number): void {
    moonbridge.setDisplayTiming(frameNs, nextFrameNs);
  }

  getStats(): string {
    return moonbridge.getStats();
  }

  getStreamRxBytes(): number {
    return moonbridge.getStreamRxBytes();
  }

  logUi(message: string): void {
    moonbridge.logUi(message);
  }

  getDiagLogSize(): number {
    return moonbridge.getDiagLogSize();
  }

  clearDiagLog(): void {
    moonbridge.clearDiagLog();
  }

  setDiagEnabled(on: boolean): void {
    moonbridge.setDiagEnabled(on);
  }

  setVideoRange(full: boolean, stretch: boolean): void {
    moonbridge.setVideoRange(full ? 1 : 0, stretch ? 1 : 0);
  }

  sendControllerEvent(flags: number, lt: number, rt: number, lx: number, ly: number,
    rx: number, ry: number): void {
    moonbridge.sendControllerEvent(flags, lt, rt, lx, ly, rx, ry);
  }

  setViewOnly(enabled: boolean): void {
    moonbridge.setViewOnly(enabled ? 1 : 0);
  }



  emitTestEvent(message: string): void {
    moonbridge.emitTestEvent(message);
  }

  async pairBegin(host: string): Promise<string> {
    return moonbridge.pairBegin(host);
  }

  async pairComplete(host: string, pin: string): Promise<string> {
    return moonbridge.pairComplete(host, pin);
  }

  async getHostInfo(host: string, pairedProbe: boolean = false, checkOldTunnel: boolean = false): Promise<string> {
    return moonbridge.getHostInfo(host, pairedProbe, checkOldTunnel);
  }

  async getAppList(host: string): Promise<string> {
    return moonbridge.getAppList(host);
  }

  async launchApp(host: string, appId: number, width: number, height: number, fps: number,
    bitrate: number, riKeyHex: string, riKeyId: number, virtualDisplay: boolean,
    audioConfiguration: number, sops: boolean, hostAudio: boolean, resume: boolean): Promise<string> {
    return moonbridge.launchApp(host, appId, width, height, fps, bitrate, riKeyHex, riKeyId,
      virtualDisplay ? 1 : 0, audioConfiguration, sops ? 1 : 0, hostAudio ? 1 : 0, resume ? 1 : 0);
  }

  async quitApp(host: string): Promise<number> {
    return moonbridge.quitApp(host);
  }

  generateRiKey(): string {
    return moonbridge.generateRiKey();
  }

  sendMouseMove(deltaX: number, deltaY: number): void {
    moonbridge.sendMouseMove(deltaX, deltaY);
  }

  sendMousePosition(x: number, y: number, refWidth: number, refHeight: number): void {
    moonbridge.sendMousePosition(x, y, refWidth, refHeight);
  }

  sendMouseButton(buttonEvent: number, mouseButton: number): void {
    moonbridge.sendMouseButton(buttonEvent, mouseButton);
  }

  sendMouseScroll(amount: number, horizontal: boolean = false): void {
    moonbridge.sendMouseScroll(amount, horizontal ? 1 : 0);
  }

  setAudioMuted(muted: boolean): void {
    moonbridge.setAudioMuted(muted ? 1 : 0);
  }

  sendUtf8Text(text: string): void {
    moonbridge.sendUtf8Text(text);
  }

  sendScreenTouch(type: number, id: number, x: number, y: number): number {
    return moonbridge.sendTouch(type, id, x, y, 0, 0, 0, 0);
  }

  sendKeyboard(keyMap: number, keyDirection: number, modifier: number, flags: number): void {
    moonbridge.sendKeyboard(keyMap, keyDirection, modifier, flags);
  }

  async startConnection(address: string, appVersion: string, gfeVersion: string, rtspSessionUrl: string,
    serverCodecModeSupport: number, width: number, height: number, fps: number, bitrate: number,
    packetSize: number, streamingRemotely: number, audioConfiguration: number, supportedVideoFormats: number,
    clientRefreshRateX100: number, riKeyHex: string, riKeyIvHex: string, videoCapabilities: number,
    colorSpace: number, colorRange: number, adaptiveRate: number = 0): Promise<number> {
    return moonbridge.startConnection(address, appVersion, gfeVersion, rtspSessionUrl,
      serverCodecModeSupport, width, height, fps, bitrate, packetSize, streamingRemotely,
      audioConfiguration, supportedVideoFormats, clientRefreshRateX100, riKeyHex, riKeyIvHex,
      videoCapabilities, colorSpace, colorRange, adaptiveRate);
  }

  stopConnection(): Promise<void> {
    return moonbridge.stopConnection();
  }
}

export class MoonHostInfo {
  pairedIdentity: string = '';
  online: boolean = false;
  hostname: string = '';
  appVersion: string = '';
  pairStatus: number = 0;
  httpsPort: number = 47984;
  serverCodecModeSupport: number = 0;
  runningGameId: number = 0;
  state: string = '';
  error: string = '';
}

export class MoonApp {
  id: number = 0;
  title: string = '';
  hdr: boolean = false;
}

export class MoonAppList {
  error: string = '';
  apps: MoonApp[] = [];
}

export class MoonLaunchResult {
  ok: boolean = false;
  sessionUrl: string = '';
  error: string = '';
}
