import { display, PiPWindow, router, window } from '@kit.ArkUI';
import { abilityAccessCtrl } from '@kit.AbilityKit';
import { VoicePhase, VoiceSession } from '../common/VoiceSession';
import { StreamTextPanel } from './TransferPanel';
import { displaySync } from '@kit.ArkGraphics2D';
import { AppTheme, RouteParams } from '../common/AppTheme';
import { VideoHealth } from '../common/VideoHealth';
import { StreamSample, StreamWindow } from '../common/StreamWindow';
import { promptAction } from '@kit.ArkUI';
import { MoonBridgeService, MoonHostInfo, MoonLaunchResult } from '../services/MoonBridgeService';
import { HostEntry, HostStore } from '../services/HostStore';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { KeyCode } from '@kit.InputKit';

const desktopKeys: Map<number, number> = new Map([
  [KeyCode.KEYCODE_ENTER, 0x0D], [KeyCode.KEYCODE_ESCAPE, 0x1B], [KeyCode.KEYCODE_DEL, 0x08],
  [KeyCode.KEYCODE_TAB, 0x09], [KeyCode.KEYCODE_SPACE, 0x20], [KeyCode.KEYCODE_CAPS_LOCK, 0x14],
  [KeyCode.KEYCODE_DPAD_LEFT, 0x25], [KeyCode.KEYCODE_DPAD_UP, 0x26],
  [KeyCode.KEYCODE_DPAD_RIGHT, 0x27], [KeyCode.KEYCODE_DPAD_DOWN, 0x28],
  [KeyCode.KEYCODE_MOVE_HOME, 0x24], [KeyCode.KEYCODE_MOVE_END, 0x23],
  [KeyCode.KEYCODE_PAGE_UP, 0x21], [KeyCode.KEYCODE_PAGE_DOWN, 0x22],
  [KeyCode.KEYCODE_INSERT, 0x2D], [KeyCode.KEYCODE_FORWARD_DEL, 0x2E],
  [KeyCode.KEYCODE_SHIFT_LEFT, 0xA0], [KeyCode.KEYCODE_SHIFT_RIGHT, 0xA1],
  [KeyCode.KEYCODE_CTRL_LEFT, 0xA2], [KeyCode.KEYCODE_CTRL_RIGHT, 0xA3],
  [KeyCode.KEYCODE_ALT_LEFT, 0xA4], [KeyCode.KEYCODE_ALT_RIGHT, 0xA5],
  [KeyCode.KEYCODE_META_LEFT, 0x5B], [KeyCode.KEYCODE_META_RIGHT, 0x5C],
  [KeyCode.KEYCODE_SEMICOLON, 0xBA], [KeyCode.KEYCODE_EQUALS, 0xBB], [KeyCode.KEYCODE_COMMA, 0xBC],
  [KeyCode.KEYCODE_MINUS, 0xBD], [KeyCode.KEYCODE_PERIOD, 0xBE], [KeyCode.KEYCODE_SLASH, 0xBF],
  [KeyCode.KEYCODE_GRAVE, 0xC0], [KeyCode.KEYCODE_LEFT_BRACKET, 0xDB],
  [KeyCode.KEYCODE_BACKSLASH, 0xDC], [KeyCode.KEYCODE_RIGHT_BRACKET, 0xDD],
  [KeyCode.KEYCODE_APOSTROPHE, 0xDE],
]);

function desktopKey(code: number): number {
  if (code >= KeyCode.KEYCODE_A && code <= KeyCode.KEYCODE_Z) {
    return 0x41 + code - KeyCode.KEYCODE_A;
  }
  if (code >= KeyCode.KEYCODE_0 && code <= KeyCode.KEYCODE_9) {
    return 0x30 + code - KeyCode.KEYCODE_0;
  }
  if (code >= KeyCode.KEYCODE_F1 && code <= KeyCode.KEYCODE_F12) {
    return 0x70 + code - KeyCode.KEYCODE_F1;
  }
  return desktopKeys.get(code) ?? 0;
}

interface ResumeTunnelState {
  State: string;
  Value?: string;
  VideoPackets?: number;
  VideoMissing?: number;
}

class VideoSetupInfo {
  width: number = 0;
  height: number = 0;
}

class StreamKey {
  label: string;
  code: number;
  modifier: number;

  constructor(label: string, code: number, modifier: number = 0) {
    this.label = label;
    this.code = code;
    this.modifier = modifier;
  }
}

class TouchBinding {
  x: number;
  y: number;

  constructor(x: number, y: number) {
    this.x = x;
    this.y = y;
  }
}

const desktopKeyRows: StreamKey[][] = [
  [new StreamKey('1', 49), new StreamKey('2', 50), new StreamKey('3', 51), new StreamKey('4', 52), new StreamKey('5', 53),
    new StreamKey('6', 54), new StreamKey('7', 55), new StreamKey('8', 56), new StreamKey('9', 57), new StreamKey('0', 48)],
  [new StreamKey('Q', 81), new StreamKey('W', 87), new StreamKey('E', 69), new StreamKey('R', 82), new StreamKey('T', 84),
    new StreamKey('Y', 89), new StreamKey('U', 85), new StreamKey('I', 73), new StreamKey('O', 79), new StreamKey('P', 80)],
  [new StreamKey('A', 65), new StreamKey('S', 83), new StreamKey('D', 68), new StreamKey('F', 70), new StreamKey('G', 71),
    new StreamKey('H', 72), new StreamKey('J', 74), new StreamKey('K', 75), new StreamKey('L', 76), new StreamKey('⌫', 8)],
  [new StreamKey('Z', 90), new StreamKey('X', 88), new StreamKey('C', 67), new StreamKey('V', 86), new StreamKey('B', 66),
    new StreamKey('N', 78), new StreamKey('M', 77), new StreamKey('Space', 32), new StreamKey('Enter', 13)]
];
const extraKeyRows: StreamKey[][] = [
  [new StreamKey('Esc', 27), new StreamKey('Tab', 9), new StreamKey('Home', 36), new StreamKey('End', 35),
    new StreamKey('PgUp', 33), new StreamKey('PgDn', 34), new StreamKey('Del', 46)],
  [new StreamKey('←', 37), new StreamKey('↑', 38), new StreamKey('→', 39), new StreamKey('↓', 40)],
  [new StreamKey('F1', 112), new StreamKey('F2', 113), new StreamKey('F3', 114), new StreamKey('F4', 115),
    new StreamKey('F5', 116), new StreamKey('F6', 117)],
  [new StreamKey('F7', 118), new StreamKey('F8', 119), new StreamKey('F9', 120), new StreamKey('F10', 121),
    new StreamKey('F11', 122), new StreamKey('F12', 123)]
];
const keyboardModifiers: StreamKey[] = [new StreamKey('Ctrl', 0xA2, 2), new StreamKey('Shift', 0xA0, 1),
  new StreamKey('Alt', 0xA4, 4), new StreamKey('⊞', 0x5B, 8)];

class StreamStats {
  videoFormat: string = '';
  fps: number = 0;
  hostLatencyMs: number = 0;
  assemblyMs: number = 0;
  localDecodeUs: number = -1;
  rttUs: number = 0;
  pendingVideoFrames: number = 0;
  framesSubmitted: number = 0;
  sourceFrame?: number;
  sessionFrames?: number;
  framesRendered: number = 0;
  lastRenderAgeMs: number = 0;
  peakRenderGapMs: number = 0;
  bytesSubmitted: number = 0;
  lastFrameAgeMs: number = 0;
}

@Entry
@Component
struct StreamPage {
  @StorageLink('lightTheme') lightTheme: boolean = true;
  @StorageLink('streamWidth') streamWidth: number = 1280;
  @StorageLink('streamHeight') streamHeight: number = 800;
  @StorageLink('streamFps') streamFps: number = 60;
  @StorageLink('streamBitrate') streamBitrate: number = 30000;
  @StorageLink('videoCodec') videoCodec: number = 0;
  @StorageLink('audioConfig') audioConfig: number = 0x302CA;
  @StorageLink('enableSops') enableSops: boolean = true;
  @StorageLink('hostAudio') hostAudio: boolean = true;
  @StorageLink('gamepadEnabled') gamepadEnabled: boolean = false;
  @StorageLink('gamepadMode') gamepadMode: number = 0;
  @StorageLink('touchpadMode') touchpadMode: boolean = false;
  @StorageLink('nativeTouchMode') nativeTouchMode: boolean = false;
  @StorageLink('touchpadSensitivity') touchpadSensitivity: number = 2;
  @StorageLink('stretchVideo') stretchVideo: boolean = false;
  @StorageLink('fullRange') fullRange: boolean = false;
  @StorageLink('smartMouse') smartMouse: boolean = true;
  @StorageLink('longPressMs') longPressMs: number = 700;
  @StorageLink('scrollInvert') scrollInvert: boolean = false;
  @StorageLink('tpLongPressMs') tpLongPressMs: number = 700;
  @StorageLink('tpScrollInvert') tpScrollInvert: boolean = false;
  @StorageLink('immersiveMode') immersiveMode: boolean = false;
  @StorageLink('escOnSwipe') escOnSwipe: boolean = false;
  @StorageLink('gamepadDeadzone') gamepadDeadzone: number = 7;
  @StorageLink('gamepadFlipFace') gamepadFlipFace: boolean = false;
  @StorageLink('showPerf') showPerf: boolean = true;
  @StorageLink('useVirtualDisplay') useVirtualDisplay: boolean = false;
  @StorageLink('adaptiveBitrate') adaptiveBitrate: boolean = true;
  @StorageLink('streamAutoRate') liveRateControl: boolean = true;
  @State statusText: string = '准备串流...';
  @State connected: boolean = false;
  @State viewOnly: boolean = false;
  @State showControls: boolean = true;
  @State openOperation: boolean = false;
  @State editSize: string = '';
  @State editFps: number = 60;
  @State editKbps: number = 30000;
  @State editAuto: boolean = true;
  @State operationSection: string = '';
  @State muted: boolean = false;
  @State voicePhase: VoicePhase = VoicePhase.Idle;
  @State voiceMode: number = 0;
  @State voiceNotice: string = '';
  private voiceTimer: number = -1;
  private voice?: VoiceSession;
  @State rotatePortrait: boolean = false;
  @State virtualMouseEnabled: boolean = true;
  @State keyMappingEnabled: boolean = false;
  @State mappedCount: number = 0;
  @State mappingStep: number = 0;
  private mappingTarget?: TouchBinding;
  private touchBindings: Map<number, TouchBinding> = new Map();
  private mappedDown: Set<number> = new Set();
  private pip?: PiPWindow.PiPController;
  private pipStarting: boolean = false;
  private pipRequest: number = 0;
  @State mouseExpanded: boolean = false;
  @State mouseX: number = -1;
  @State mouseY: number = -1;
  @State wheelOpen: boolean = false;
  private wheelDotX: number = 0;
  private wheelDotY: number = 0;
  private wheelCanvas: CanvasRenderingContext2D = new CanvasRenderingContext2D();
  @State keyboardOpen: boolean = false;
  @State keyboardText: string = '';
  @State keyboardTab: number = 0;
  @State keyboardPage: number = 0;
  @State keyboardChord: boolean = false;
  @State keyboardMods: number = 0;
  private dragX: number = 0;
  private dragY: number = 0;
  private wheelOffset: number = 0;
  private editingLocalText: boolean = false;
  private wheelRemainderX: number = 0;
  private wheelRemainderY: number = 0;
  private desktopMouseX: number = -100;
  private desktopMouseY: number = -100;
  private desktopLeftDown: boolean = false;
  private convertedWheelId: number = -1;
  private convertedWheelY: number = 0;
  private convertedWheelDistance: number = 0;
  private convertedWheelSteps: number = 0;
  private wheelTouchId: number = -1;
  private wheelDelay: number = -1;
  private wheelRepeat: number = -1;
  private wheelOriginX: number = 0;
  private wheelOriginY: number = 0;
  private screenTouches: Set<number> = new Set();
  @State statsText: string = '';
  @State netText: string = '';
  @State warningText: string = '';
  @State suggestedRate: number = 0;
  private lastStatsBytes: number = 0;
  private lastRenderedFrames: number = 0;
  private lastSubmittedFrames: number = 0;
  private lastStatsMs: number = 0;
  private lastSysBytes: number = 0;
  private lastSysMs: number = 0;
  @State sysNetText: string = '';
  private videoHealth: VideoHealth = new VideoHealth();
  private streamWindow: StreamWindow = new StreamWindow();
  @State private qualitySummary: string = '';
  private sessionBitrate: number = 0;
  private sessionLiveRate: boolean = false;
  private sessionFps: number = 60;
  private frameSync?: displaySync.DisplaySync;
  private syncTicks: number = 0;
  private restarting: boolean = false;
  private starting: boolean = false;
  private padFlags: number = 0;
  private padLt: number = 0;
  private padRt: number = 0;
  private padLx: number = 0;
  private padLy: number = 0;
  private padRx: number = 0;
  private padRy: number = 0;
  @State videoAspect: number = 1.6;
  @State viewportWidth: number = 0;
  @State viewportHeight: number = 0;
  private bridge: MoonBridgeService = MoonBridgeService.get();
  private xController: XComponentController = new XComponentController();
  private address: string = '';
  private appId: number = 0;
  private appTitle: string = '';
  private started: boolean = false;
  private statsTimer: number = -1;
  private controlsTimer: number = -1;
  private videoWidthVp: number = 1;
  private videoHeightVp: number = 1;
  private lastScrollY: number = 0;
  private singleFingerDown: boolean = false;
  private tpLastX: number = 0;
  private tpLastY: number = 0;
  private tpStartMs: number = 0;
  private tpMoved: boolean = false;
  private tpTwoFinger: boolean = false;
  private tpTwoMoved: boolean = false;
  private tpSuppressSingle: boolean = false;
  private tpTwoStartMs: number = 0;
  private tpTwoStartX: number = 0;
  private tpTwoStartY: number = 0;
  private tpLastTapMs: number = 0;
  private tpLastTapX: number = 0;
  private tpLastTapY: number = 0;
  private tpTapIsDouble: boolean = false;
  private absLastTapMs: number = 0;
  private absLastTapX: number = 0;
  private absLastTapY: number = 0;
  private absTapIsDouble: boolean = false;
  private absDownX: number = 0;
  private absDownY: number = 0;
  private absDragging: boolean = false;
  private touchStartMs: number = 0;
  private exiting: boolean = false;
  private heldKeys: Set<number> = new Set<number>();
  private swipeEscapeUp?: () => void;
  private stopRequested: boolean = false;
  private pageHidden: boolean = false;
  private leftToBackground: boolean = false;
  private retryCount: number = 0;
  private streamEpoch: number = 0;
  private stopTask: Promise<void> | undefined = undefined;
  private activeIdentity: string = '';
  private guestGeneration: number = -1;
  private resumeIdentity: string = '';
  private resumeTimer: number = -1;
  private resumeStarted: number = 0;
  private renewingTunnel: boolean = false;
  private backgroundAt: number = 0;

  aboutToAppear(): void {
    this.voice = new VoiceSession(this.bridge, (phase: VoicePhase, mode: number, message: string) => {
      this.voicePhase = phase;
      this.voiceMode = mode;
      this.voiceNotice = message;
      if (phase === VoicePhase.Idle) {
        if (this.voiceTimer >= 0) { clearInterval(this.voiceTimer); this.voiceTimer = -1; }
        this.bridge.setAudioMuted(this.muted);
        if (message && !this.exiting && !this.openOperation) {
          promptAction.showToast({ message: message, duration: 3000 });
        }
      } else if (phase === VoicePhase.Active) {
        // The desktop mix may contain the return voice; avoid playing it twice.
        this.bridge.setAudioMuted(true);
      }
    });
    this.bridge.ensureInit(getContext(this).filesDir);
    this.videoAspect = this.streamWidth / this.streamHeight;
    if (this.bridge.isStreamPaused()) {
      // App was killed/suspended while streaming; go back to the app list
      // instead of reconnecting automatically.
      this.exiting = true;
      this.scheduleExitBack(100);
      return;
    }
    const params = router.getParams() as RouteParams;
    if (params !== undefined && params.address !== undefined) {
      this.address = params.address;
      this.appId = params.appId ?? 0;
      this.appTitle = params.appTitle ?? '';
      this.viewOnly = params.viewOnly === true;
      this.guestGeneration = params.guestGeneration ?? -1;
      this.activeIdentity = params.pairedIdentity ?? '';
    }
    this.bridge.setViewOnly(this.viewOnly);
    this.bridge.setAudioMuted(this.muted);
    this.enterFullscreen();
    this.listenForStream();
    this.scheduleHideControls();
  }

  private listenForStream(): void {
    const epoch = this.streamEpoch;
    this.bridge.setEventCallback((type: string, payload: string) => {
      if (this.exiting || epoch !== this.streamEpoch) { return; }
      if (!this.guestCurrent()) { this.returnToDevices(); return; }
      if (type === 'connected') {
        if (!this.connected) { this.closeControls(); }
        this.connected = true;
        if (this.resumeTimer >= 0) {
          hilog.info(0x0000, 'LinkDeskResume', 'connected after %{public}d ms', Date.now() - this.resumeStarted);
        }
        this.endResume();
        this.retryCount = 0;
        this.statusText = '';
        this.startStatsPolling();
      } else if (type === 'terminated') {
        const wasConnected = this.connected;
        this.voice?.stop();
        this.resetDesktopMouse();
        this.closeWheel();
        this.connected = false;
        // The dropped transport cannot deliver key-up events. Never carry
        // those modifiers, touches or a local editor into its replacement.
        this.swipeEscapeUp = undefined;
        this.heldKeys.clear();
        this.mappedDown.clear();
        this.screenTouches.clear();
        this.resetPadState();
        this.resetTransientInput();
        this.closeControls();
        // Surface taps may be disabled in view-only or expanded-mouse mode.
        // Keep the standalone exit button accessible during a reconnect.
        this.showControls = true;
        this.stopStatsPolling();
        // Native connected/terminated events may both arrive before the
        // launch promise settles. A live desktop still needs its retry.
        if ((this.starting && !wasConnected) || this.restarting) {
          return;
        }
        if (!this.exiting && this.retryCount < 2) {
          // The user can background the app during either retry delay.
          // Only preserve the identity of a stream that actually connected.
          if (wasConnected) { this.resumeIdentity = this.activeIdentity; }
          this.retryCount = this.retryCount + 1;
          this.statusText = '连接中断，正在重连（' + this.retryCount.toString() + '/2）...';
          const delay: number = 3000 + this.retryCount * 2000;
          setTimeout(() => {
            if (!this.exiting && epoch === this.streamEpoch) {
              this.startStream();
            }
          }, delay);
        } else if (!this.exiting) {
          this.resumeIdentity = '';
          this.statusText = '串流已断开';
        }
      } else if (type === 'videoSetup') {
        this.statusText = '';
        const setup = JSON.parse(payload) as VideoSetupInfo;
        if (setup.width > 0 && setup.height > 0) {
          this.videoAspect = setup.width / setup.height;
        }
      }
    });
  }

  private endResume(): void {
    if (this.resumeTimer >= 0) { clearTimeout(this.resumeTimer); }
    this.resumeTimer = -1;
    this.resumeIdentity = '';
  }

  private guestCurrent(): boolean {
    if (this.address !== MoonBridgeService.DIRECT_HOST) { return true; }
    if (this.guestGeneration < 0) { return !HostStore.isGuest(); }
    return HostStore.isGuest() && this.bridge.directGeneration === this.guestGeneration;
  }

  private returnToDevices(): void {
    this.endResume();
    this.exiting = true;
    this.requestStop();
    this.exitFullscreen();
    router.back();
  }

  onPageHide(): void {
    this.pageHidden = true;
    this.voice?.stop();
    this.resetTransientInput();
    this.closeControls();
    this.cancelScreenTouches();
    this.closeWheel();
    if (this.exiting) { return; }
    this.releaseHeldKeys();
    this.pauseHiddenStream();
  }

  private pauseHiddenStream(): void {
    if (!this.pageHidden || this.exiting || this.pipStarting || this.pip !== undefined) { return; }
    const target = this.connected ? this.activeIdentity : this.resumeIdentity;
    this.endResume();
    this.resumeIdentity = target;
    this.stopStatsPolling();
    this.bridge.markStreamPaused(true);
    this.exiting = true;
    this.connected = false;
    this.leftToBackground = true;
    this.backgroundAt = Date.now();
    this.requestStop();
    this.exitFullscreen();
  }

  onPageShow(): void {
    this.pageHidden = false;
    if (!this.leftToBackground) { return; }
    this.leftToBackground = false;
    if (!this.resumeIdentity || !this.guestCurrent()) {
      this.returnToDevices();
      return;
    }
    this.exiting = false;
    this.statusText = '正在恢复上次的远程桌面…';
    this.closeControls();
    this.enterFullscreen();
    const epoch = this.streamEpoch;
    this.resumeStarted = Date.now();
    this.renewingTunnel = false;
    hilog.info(0x0000, 'LinkDeskResume', 'foreground');
    this.armResumeTimeout(epoch, 8000, true);
    this.resumeDesktop(epoch);
  }

  private armResumeTimeout(epoch: number, delay: number, allowHandshake: boolean = false): void {
    if (this.resumeTimer >= 0) { clearTimeout(this.resumeTimer); }
    this.resumeTimer = setTimeout(() => {
      if (this.exiting || epoch !== this.streamEpoch || this.connected) { return; }
      if (!this.guestCurrent() || this.guestGeneration >= 0) { this.returnToDevices(); return; }
      // A newly published round may become available just before the deadline.
      // Only give an already exchanged offer one handshake window. An absent
      // desktop still returns after the original eight seconds.
      if (allowHandshake && this.address === MoonBridgeService.DIRECT_HOST &&
        HostStore.directRoute()[0] === this.resumeIdentity) {
        try {
          const tunnel = JSON.parse(this.bridge.directPoll()) as ResumeTunnelState;
          // The tunnel may already be up while the pinned host query
          // is still pending. Do not count a stale pre-suspend tunnel.
          if (tunnel.State === 'checking' || (this.renewingTunnel && tunnel.State === 'connected')) {
            this.statusText = '已找到电脑，正在验证连接…';
            this.armResumeTimeout(epoch, 3500);
            return;
          }
        } catch (error) {}
      }
      hilog.info(0x0000, 'LinkDeskResume', 'return to devices after timeout');
      const entries = HostStore.load();
      for (const entry of entries) {
        if (entry.pairedIdentity === this.resumeIdentity) { entry.online = false; }
      }
      HostStore.save(entries);
      this.returnToDevices();
    }, delay);
  }

  private async resumeDesktop(epoch: number): Promise<void> {
    if (this.exiting || epoch !== this.streamEpoch) { return; }
    if (!this.guestCurrent()) { this.returnToDevices(); return; }
    const identity = this.resumeIdentity;
    const direct = this.address === MoonBridgeService.DIRECT_HOST;
    let reset = false;
    const route = HostStore.directRoute();
    let oldTunnel = direct && route[0] === identity && route[1]?.startsWith('LD-F-') &&
      this.resumeStarted - this.backgroundAt >= 8000;
    try {
      await this.stopTask;
      hilog.info(0x0000, 'LinkDeskResume', 'previous stream stopped');
      if (this.exiting || epoch !== this.streamEpoch) { return; }
      if (!this.guestCurrent()) { this.returnToDevices(); return; }
      this.stopRequested = false;
      this.listenForStream();
      while (!this.exiting && epoch === this.streamEpoch && this.resumeIdentity === identity) {
        if (!this.guestCurrent()) { this.returnToDevices(); return; }
        const saved = HostStore.load().some((entry: HostEntry): boolean => entry.address === this.address &&
          entry.paired && entry.pairedIdentity === identity);
        if (!saved) { this.returnToDevices(); return; }
        const tunnel = this.bridge.resumeTunnel;
        const ready = !direct || !tunnel || HostStore.directRoute()[0] !== identity || tunnel(identity, reset);
        if (direct && !ready) { this.renewingTunnel = true; }
        reset = false;
        if (ready) {
          hilog.info(0x0000, 'LinkDeskResume', 'probe');
          const info = JSON.parse(await this.bridge.getHostInfo(this.address, true, oldTunnel)) as MoonHostInfo;
          oldTunnel = false;
          if (this.exiting || epoch !== this.streamEpoch) { return; }
          if (!this.guestCurrent()) { this.returnToDevices(); return; }
          hilog.info(0x0000, 'LinkDeskResume', 'probe returned');
          if (info.online) {
            if (info.pairStatus !== 1 || info.pairedIdentity !== identity ||
              (info.runningGameId !== 0 && info.runningGameId !== this.appId)) {
              this.returnToDevices();
              return;
            }
            // Discovery has succeeded. Let an authenticated launch finish even
            // when it arrived on the last tick of the discovery budget.
            this.armResumeTimeout(epoch, 3500);
            this.bridge.markStreamPaused(false);
            this.bridge.setSurfaceId(this.xController.getXComponentSurfaceId());
            await this.startStream(info);
            return;
          }
          reset = direct && tunnel !== undefined && route[0] === identity;
          if (reset) { continue; }
        }
        await new Promise<void>((resolve) => { setTimeout(resolve, ready ? 300 : 80); });
      }
    } catch (error) {
      if (!this.exiting && epoch === this.streamEpoch) { this.returnToDevices(); }
    }
  }

  requestStop(): void {
    this.swipeEscapeUp?.();
    this.voice?.stop();
    this.streamEpoch++;
    this.starting = false;
    if (!this.stopRequested) {
      this.stopRequested = true;
      this.stopTask = this.bridge.stopConnection().catch(() => {});
      this.bridge.clearEventCallback();
    }
  }

  onBackPress(): boolean {
    // An explicit exit has already scheduled navigation. Letting the OS
    // navigate as well would pop a second page when the timer fires.
    if (this.exiting || this.pageHidden) { return true; }
    if (this.resumeTimer >= 0) {
      this.returnToDevices();
      return true;
    }
    if (this.immersiveMode && this.connected) {
      // Keep local drafts and transfers alive. A back gesture in their
      // editor must never cancel something in the remote application.
      if (this.escOnSwipe && !this.keepKeysLocal() && !this.keyboardOpen && !this.openOperation &&
        this.mappingStep === 0 && !this.pipStarting && this.pip === undefined && this.guestCurrent() &&
        !this.heldKeys.has(0x1B) && !this.swipeEscapeUp) {
        this.tapSwipeEscape();
      }
      return true;
    }
    this.exitRemote();
    return true;
  }

  private tapSwipeEscape(): void {
    const epoch = this.streamEpoch;
    const generation = this.bridge.directGeneration;
    const release = (): void => {
      // A transport retry can reuse the same epoch. Match the exact
      // outstanding press, even if a newer gesture has already begun.
      if (this.swipeEscapeUp !== release) { return; }
      this.swipeEscapeUp = undefined;
      if (epoch !== this.streamEpoch || !this.connected || this.viewOnly || !this.guestCurrent() ||
        (this.address === MoonBridgeService.DIRECT_HOST && generation !== this.bridge.directGeneration)) { return; }
      this.bridge.sendKeyboard(0x1B, 0x04, 0, 0);
    };
    this.swipeEscapeUp = release;
    this.bridge.sendKeyboard(0x1B, 0x03, 0, 0);
    setTimeout(release, 40);
  }

  aboutToDisappear(): void {
    this.endResume();
    this.cancelScreenTouches();
    this.closeWheel();
    this.stopSmallWindow();
    this.releaseHeldKeys();
    this.exiting = true;
    this.requestStop();
    this.stopStatsPolling();
    if (this.controlsTimer >= 0) {
      clearTimeout(this.controlsTimer);
    }
    this.exitFullscreen();
  }

  enterFullscreen(): void {
    window.getLastWindow(getContext(this)).then((win: window.Window) => {
      win.setWindowSystemBarEnable([]);
      win.setWindowKeepScreenOn(true);
    }).catch(() => {
    });
  }

  exitFullscreen(): void {
    window.getLastWindow(getContext(this)).then((win: window.Window) => {
      win.setWindowSystemBarEnable(['status', 'navigation']);
      win.setWindowKeepScreenOn(false);
      win.setPreferredOrientation(window.Orientation.AUTO_ROTATION);
    }).catch(() => {
    });
  }

  startStatsPolling(): void {
    if (this.statsTimer >= 0) {
      return;
    }
    if (this.sessionFps > 60) {
      try {
        this.frameSync = displaySync.create();
        this.syncTicks = 0;
        this.frameSync.setExpectedFrameRateRange({ min: this.sessionFps, expected: this.sessionFps, max: this.sessionFps });
        this.frameSync.on('frame', (tick: displaySync.IntervalInfo) => {
          this.syncTicks++;
          this.bridge.setDisplayTiming(tick.timestamp, tick.targetTimestamp);
        });
        this.frameSync.start();
      } catch {
        this.frameSync = undefined;
      }
    }
    this.lastStatsMs = 0;
    this.lastSysMs = 0;
    this.videoHealth = new VideoHealth();
    this.streamWindow.reset();
    this.qualitySummary = '';
    this.suggestedRate = 0;
    this.warningText = '';
    this.sysNetText = '';
    this.statsTimer = setInterval(() => {
      const raw: string = this.bridge.getStats();
      try {
        const stats = JSON.parse(raw) as StreamStats;
        const nowMs: number = Date.now();
        const sample = new StreamSample();
        sample.endMs = nowMs;
        sample.elapsedMs = this.lastStatsMs > 0 ? nowMs - this.lastStatsMs : 0;
        sample.frames = stats.framesRendered - this.lastRenderedFrames;
        sample.bytes = stats.bytesSubmitted - this.lastStatsBytes;
        sample.ticks = this.frameSync ? this.syncTicks : -1;
        const hasBaseline = sample.elapsedMs >= 250 && sample.elapsedMs <= 3000 &&
          sample.frames >= 0 && sample.bytes >= 0 && stats.framesSubmitted >= this.lastSubmittedFrames;
        const syncFps = this.lastStatsMs > 0 && nowMs > this.lastStatsMs ?
          this.syncTicks * 1000 / (nowMs - this.lastStatsMs) : 0;
        this.syncTicks = 0;
        let netMBs: number = 0;
        let renderedFps: number = 0;
        let receivedFps: number = 0;
        if (this.lastStatsMs > 0 && nowMs > this.lastStatsMs &&
            stats.bytesSubmitted >= this.lastStatsBytes) {
          netMBs = (stats.bytesSubmitted - this.lastStatsBytes) / 1048576.0 /
            ((nowMs - this.lastStatsMs) / 1000.0);
        }
        if (this.lastStatsMs > 0 && nowMs > this.lastStatsMs && stats.framesRendered >= this.lastRenderedFrames) {
          renderedFps = (stats.framesRendered - this.lastRenderedFrames) * 1000 / (nowMs - this.lastStatsMs);
        }
        if (this.lastStatsMs > 0 && nowMs > this.lastStatsMs && stats.framesSubmitted >= this.lastSubmittedFrames) {
          receivedFps = (stats.framesSubmitted - this.lastSubmittedFrames) * 1000 / (nowMs - this.lastStatsMs);
        }
        this.lastSubmittedFrames = stats.framesSubmitted;
        this.lastRenderedFrames = stats.framesRendered;
        this.lastStatsBytes = stats.bytesSubmitted;
        this.lastStatsMs = nowMs;
        if (!hasBaseline) {
          this.streamWindow.reset();
          this.qualitySummary = this.streamWindow.summary();
          this.statsText = this.qualitySummary;
          this.sysNetText = '';
          this.netText = '';
          this.warningText = '';
          this.lastSysMs = 0;
          return;
        }
        this.netText = this.streamWidth + '×' + this.streamHeight + ' @ ' + this.sessionFps +
          (this.sessionLiveRate ? '  上限 ' : '  目标 ') + (this.sessionBitrate / 1000).toFixed(1) + ' Mbps' +
          '  成帧 ' + receivedFps.toFixed(1) + ' FPS / ' + (netMBs * 8.388608).toFixed(1) + ' Mbps  ' + stats.videoFormat;
        const totalRx: number = this.bridge.getStreamRxBytes();
        if (this.lastSysMs > 0 && nowMs > this.lastSysMs && totalRx >= this.lastSysBytes) {
          const mbps: number = (totalRx - this.lastSysBytes) / 1048576.0 /
            ((nowMs - this.lastSysMs) / 1000.0);
          this.sysNetText = 'NET ' + mbps.toFixed(1) + ' MB/s (网络)' +
            (this.frameSync ? '  显示同步 ' + syncFps.toFixed(0) + ' Hz' : '') +
            (receivedFps > 0 ? '  收齐帧 ' + stats.assemblyMs.toFixed(1) + 'ms' : '') +
            (renderedFps > 0 && stats.localDecodeUs >= 0 ? '  本地出帧 ' + (stats.localDecodeUs / 1000).toFixed(1) + 'ms' : '');
        }
        this.lastSysBytes = totalRx;
        this.lastSysMs = nowMs;
        const direct = this.address === MoonBridgeService.DIRECT_HOST;
        const gap = this.videoHealth.frameGap(nowMs, stats.sourceFrame ?? -1, stats.sessionFrames ?? 0);
        if (gap >= 0) {
          this.netText += '  成帧缺口 ' + (gap * 100).toFixed(1) + '%';
        }
        let loss = -1;
        let path = '';
        if (direct) {
          try {
            const tunnel = JSON.parse(this.bridge.directPoll()) as ResumeTunnelState;
            if (tunnel.State === 'connected') {
              const route = tunnel.Value ?? '';
              path = route.startsWith('IPv6 ') ? 'IPv6 ' : (route.startsWith('IPv4 ') ? 'IPv4 ' : '');
              path += route.includes(' iroh ') ? 'iroh ' : 'ICE ';
              loss = this.videoHealth.loss(tunnel.VideoPackets ?? -1, tunnel.VideoMissing ?? 0);
              this.netText += '  纠错前缺包 ' + (loss < 0 ? '—' : (loss * 100).toFixed(1) + '%');
            }
          } catch {
            // Tunnel diagnostics are optional on older native builds.
          }
        }
        sample.setLatency(stats.rttUs, stats.hostLatencyMs, receivedFps > 0,
          direct ? this.bridge.directRttMs() : undefined);
        const latency = sample.rttMs >= 0 ? sample.rttMs.toFixed(1) + 'ms' : '—';
        const longestGap = Math.max(stats.peakRenderGapMs, stats.lastRenderAgeMs);
        sample.gapMs = stats.framesRendered > 0 ? longestGap : -1;
        this.streamWindow.add(sample);
        if (this.openOperation && this.operationSection === '连接质量') {
          this.qualitySummary = this.streamWindow.summary();
        }
        this.statsText = 'FPS ' + renderedFps.toFixed(1) + ' (解码输出)' +
          (direct ? '  P2P ' + path + 'RTT ' : '  RTT ') + latency +
          '  HOST ' + (sample.hostMs >= 0 ? sample.hostMs.toFixed(1) + 'ms' : '—') +
          '  queue ' + stats.pendingVideoFrames.toString() +
          '  末帧 ' + (stats.framesRendered > 0 ? stats.lastRenderAgeMs.toString() + 'ms' : '—') +
          '  最长帧间隔 ' + (stats.framesRendered > 0 ? longestGap.toString() + 'ms' : '—');
        this.warningText = this.adaptiveBitrate && loss >= 0.1 ? '视频纠错前缺包 ' + (loss * 100).toFixed(1) + '%' : '';
        if (this.adaptiveBitrate) {
          const message = this.videoHealth.warning(nowMs, loss, sample.hostMs, this.sessionBitrate, gap);
          this.suggestedRate = this.videoHealth.suggestedRate(nowMs);
          if (message.length > 0) {
            promptAction.showToast({ message: message, duration: 4500 });
          }
        }
      } catch (e) {
        this.statsText = '';
      }
    }, 1000);
  }

  stopStatsPolling(): void {
    this.statsText = '';
    this.netText = '';
    this.sysNetText = '';
    this.qualitySummary = '';
    this.warningText = '';
    this.suggestedRate = 0;
    if (this.frameSync) {
      this.frameSync.stop();
      this.frameSync.off('frame');
      this.frameSync = undefined;
    }
    if (this.statsTimer >= 0) {
      clearInterval(this.statsTimer);
      this.statsTimer = -1;
    }
  }

  scheduleHideControls(): void {
    if (this.controlsTimer >= 0) {
      clearTimeout(this.controlsTimer);
    }
    const timer: number = setTimeout(() => {
      if (this.controlsTimer !== timer) { return; }
      this.controlsTimer = -1;
      // A three-finger tap opens the rail on a timer. Once the user
      // opens a panel, the panel owns focus until it is closed.
      if (!this.openOperation) { this.showControls = false; }
    }, 4000);
    this.controlsTimer = timer;
  }

  toggleControls(): void {
    if (this.showControls) { this.closeControls(); return; }
    this.showControls = true;
    this.scheduleHideControls();
  }

  async startStream(verified?: MoonHostInfo): Promise<void> {
    if (this.connected || this.exiting || this.starting) {
      return;
    }
    if (!this.guestCurrent()) { this.returnToDevices(); return; }
    this.starting = true;
    const epoch = this.streamEpoch;
    try {
      const info = verified ?? JSON.parse(await this.bridge.getHostInfo(this.address, true)) as MoonHostInfo;
      if (epoch !== this.streamEpoch || this.exiting) { return; }
      if (!this.guestCurrent() || !info.online || info.pairStatus !== 1 || !info.pairedIdentity ||
        (this.activeIdentity && info.pairedIdentity !== this.activeIdentity)) {
        this.returnToDevices();
        return;
      }
      this.activeIdentity = info.pairedIdentity;
      const direct = this.address === MoonBridgeService.DIRECT_HOST;
      this.sessionFps = this.streamFps;
      try {
        const modes: number[] = display.getDefaultDisplaySync().supportedRefreshRates ?? [];
        const maximum: number = modes.reduce((a: number, b: number): number => Math.max(a, b), 0);
        if (maximum > 0) this.sessionFps = Math.min(this.streamFps, maximum);
      } catch {
        // Older display services may not report their supported modes.
      }
      this.sessionBitrate = this.streamBitrate;
      this.sessionLiveRate = this.liveRateControl;
      const effectiveBitrate: number = this.sessionBitrate;
      this.bridge.setVideoRange(this.fullRange, this.stretchVideo);
      const riParts: string[] = this.bridge.generateRiKey().split(':');
      const riKeyHex: string = riParts[0];
      const riKeyId: number = Number.parseInt(riParts[1]);
      const titleLower: string = this.appTitle.toLowerCase();
      const wantVirtualDisplay: boolean = this.useVirtualDisplay ||
        titleLower.indexOf('virtual display') >= 0 || this.appTitle.indexOf('虚拟') >= 0;
      const launchText: string = await this.bridge.launchApp(this.address, this.appId,
        this.streamWidth, this.streamHeight, this.sessionFps, effectiveBitrate, riKeyHex, riKeyId,
        wantVirtualDisplay, this.audioConfig, this.enableSops, this.hostAudio,
        this.appId > 0 && info.runningGameId === this.appId);
      if (epoch !== this.streamEpoch || this.exiting) { return; }
      if (!this.guestCurrent()) { this.returnToDevices(); return; }
      const launch = JSON.parse(launchText) as MoonLaunchResult;
      if (!launch.ok) {
        const message: string = launch.error === 'gamesession0'
          ? '主机上已有应用在运行' : ('启动应用失败: ' + launch.error);
        promptAction.showToast({ message: message });
        this.statusText = message;
        setTimeout(() => {
          if (epoch === this.streamEpoch && !this.exiting) { this.returnToDevices(); }
        }, 1200);
        return;
      }
      const unsignedId: number = riKeyId >>> 0;
      let ivHex: string = unsignedId.toString(16).toUpperCase();
      while (ivHex.length < 8) {
        ivHex = '0' + ivHex;
      }
      while (ivHex.length < 32) {
        ivHex = ivHex + '0';
      }
      this.statusText = '正在建立连接...';
      let supportedFormats: number = 0x0101;
      if (this.videoCodec === 1) {
        supportedFormats = 0x0001;
      } else if (this.videoCodec === 2) {
        supportedFormats = 0x0100;
      }
      if (this.resumeTimer >= 0) { hilog.info(0x0000, 'LinkDeskResume', 'launch confirmed'); }
      const ret: number = await this.bridge.startConnection(this.address, info.appVersion, '',
        launch.sessionUrl, info.serverCodecModeSupport, this.streamWidth, this.streamHeight,
        this.sessionFps, effectiveBitrate, direct ? 944 : 1024, 0, this.audioConfig, supportedFormats, 0, riKeyHex,
        ivHex, 0, 1,
        this.fullRange ? 1 : 0, this.sessionLiveRate ? 1 : 0);
      if (epoch !== this.streamEpoch || this.exiting) { return; }
      if (!this.guestCurrent()) { this.returnToDevices(); return; }
      if (ret !== 0 && !this.connected) {
        const message: string = '连接失败: ' + ret.toString();
        this.statusText = message;
        promptAction.showToast({ message: message });
        setTimeout(() => {
          if (epoch === this.streamEpoch && !this.exiting) { this.returnToDevices(); }
        }, 1500);
      } else if (ret === 0) {
        this.statusText = '';
      }
    } catch (error) {
      if (epoch !== this.streamEpoch || this.exiting) { return; }
      if (!this.guestCurrent()) { this.returnToDevices(); return; }
      this.statusText = '串流启动失败，请检查电脑的被控服务和网络。';
      promptAction.showToast({ message: this.statusText });
      setTimeout(() => {
        if (epoch === this.streamEpoch && !this.exiting && !this.connected) { this.returnToDevices(); }
      }, 1500);
    } finally {
      if (epoch === this.streamEpoch) { this.starting = false; }
    }
  }

  private cancelScreenTouches(): void {
    this.resetDesktopMouse();
    if (this.screenTouches.size > 0 || this.mappedDown.size > 0) {
      this.bridge.sendScreenTouch(7, 0, 0, 0);
      this.screenTouches.clear();
      this.mappedDown.clear();
    }
  }

  private forwardScreenTouch(event: TouchEvent): boolean {
    if (event.type === TouchType.Cancel) {
      this.cancelScreenTouches();
      return true;
    }
    const down = event.type === TouchType.Down;
    const up = event.type === TouchType.Up;
    const type = down ? 1 : up ? 2 : 3;
    const changed = event.type === TouchType.Move ? event.touches : event.changedTouches;
    for (const touch of changed) {
      if (!down && !this.screenTouches.has(touch.id)) { continue; }
      const x = Math.max(0, Math.min(1, touch.x / this.videoWidthVp));
      const y = Math.max(0, Math.min(1, touch.y / this.videoHeightVp));
      const result = this.bridge.sendScreenTouch(type, touch.id, x, y);
      if (down && result === -5501) {
        this.nativeTouchMode = false;
        promptAction.showToast({ message: '这台电脑暂不支持触屏输入，已切回鼠标模式' });
        return false;
      }
      if (down && result === 0) { this.screenTouches.add(touch.id); }
      if (up) { this.screenTouches.delete(touch.id); }
    }
    return true;
  }

  handleTouch(event: TouchEvent): void {
    if (this.viewOnly || this.pageHidden || this.exiting) { return; }
    if (this.handleConvertedMouse(event)) { return; }
    if (this.mappingStep !== 0) {
      if (this.mappingStep === 1 && event.type === TouchType.Up && event.changedTouches.length === 1) {
        const touch = event.changedTouches[0];
        this.mappingTarget = new TouchBinding(touch.x / this.videoWidthVp, touch.y / this.videoHeightVp);
        this.mappingStep = 2;
      }
      return;
    }
    if (this.mouseExpanded) { return; }
    if (this.connected && this.nativeTouchMode && this.forwardScreenTouch(event)) {
      return;
    }
    // HarmonyOS can cancel the gesture without a final touch coordinate
    // when another window takes focus. A cancellation is never a tap.
    if (event.type === TouchType.Cancel) {
      this.cancelPointerGesture();
      return;
    }
    if (this.touchpadMode) {
      this.handleTouchpad(event);
      return;
    }
    if (!this.smartMouse) {
      if (event.touches.length >= 3 && event.type === TouchType.Down) {
        this.toggleControls();
      }
      return;
    }
    // A second contact takes ownership of the gesture. Finish the old
    // drag once, before the two-finger scroll or three-finger toolbar.
    if (event.touches.length >= 2 && this.singleFingerDown) { this.cancelPointerGesture(); }
    if (event.touches.length >= 3) {
      if (event.type === TouchType.Down) {
        this.toggleControls();
      }
      return;
    }
    if (event.touches.length >= 2) {
      const y: number = (event.touches[0].y + event.touches[1].y) / 2;
      if (this.lastScrollY > 0) {
        const dy: number = y - this.lastScrollY;
        if (Math.abs(dy) > 3) {
          const dir: number = this.scrollInvert ? 1 : -1;
          this.bridge.sendMouseScroll(dir * Math.round(dy * 4));
        }
      }
      this.lastScrollY = y;
      return;
    }
    this.lastScrollY = 0;
    if (event.type === TouchType.Down) {
      if (!this.connected) {
        this.toggleControls();
        return;
      }
      const touch = event.touches[0];
      const nowMs: number = Date.now();
      const near: boolean = this.smartMouse &&
        nowMs - this.absLastTapMs < 350 &&
        Math.abs(touch.x - this.absLastTapX) < 14 &&
        Math.abs(touch.y - this.absLastTapY) < 14;
      this.absTapIsDouble = near && this.absLastTapMs > 0;
      this.absDownX = touch.x;
      this.absDownY = touch.y;
      this.absDragging = false;
      this.singleFingerDown = true;
      this.touchStartMs = nowMs;
    } else if (event.type === TouchType.Move) {
      if (event.touches.length === 1 && this.singleFingerDown) {
        const touch = event.touches[0];
        if (!this.absDragging) {
          const moved: number = Math.max(Math.abs(touch.x - this.absDownX),
            Math.abs(touch.y - this.absDownY));
          if (moved > 6) {
            this.absDragging = true;
            this.bridge.sendMousePosition(this.absDownX, this.absDownY,
              this.videoWidthVp, this.videoHeightVp);
            this.bridge.sendMouseButton(0x07, 0x01);
          }
        }
        if (this.absDragging) {
          this.bridge.sendMousePosition(touch.x, touch.y, this.videoWidthVp, this.videoHeightVp);
        }
      }
    } else if (event.type === TouchType.Up) {
      if (this.singleFingerDown) {
        this.singleFingerDown = false;
        const touch: TouchObject = event.touches.length > 0 ? event.touches[0] : event.changedTouches[0];
        const held: number = Date.now() - this.touchStartMs;
        if (this.absDragging) {
          this.bridge.sendMouseButton(0x08, 0x01);
          this.absDragging = false;
          this.absLastTapMs = 0;
        } else if (this.smartMouse && held >= this.longPressMs) {
          this.bridge.sendMousePosition(touch.x, touch.y, this.videoWidthVp, this.videoHeightVp);
          this.bridge.sendMouseButton(0x07, 0x03);
          this.bridge.sendMouseButton(0x08, 0x03);
          this.absLastTapMs = 0;
        } else {
          if (this.absTapIsDouble) {
            this.bridge.sendMousePosition(this.absLastTapX, this.absLastTapY,
              this.videoWidthVp, this.videoHeightVp);
          } else {
            this.bridge.sendMousePosition(touch.x, touch.y, this.videoWidthVp, this.videoHeightVp);
            this.absLastTapX = touch.x;
            this.absLastTapY = touch.y;
          }
          this.bridge.sendMouseButton(0x07, 0x01);
          this.bridge.sendMouseButton(0x08, 0x01);
          this.absLastTapMs = this.absTapIsDouble ? 0 : Date.now();
        }
        if (!this.smartMouse && held > 600) {
          this.showControls = true;
          this.scheduleHideControls();
        }
      }
    }
  }

  handleTouchpad(event: TouchEvent): void {
    if (event.touches.length >= 3) {
      if (event.type === TouchType.Down) {
        this.toggleControls();
      }
      return;
    }
    if (!this.connected) {
      if (event.type === TouchType.Down) {
        this.toggleControls();
      }
      return;
    }
    if (event.touches.length >= 2) {
      const avgX: number = (event.touches[0].x + event.touches[1].x) / 2;
      const avgY: number = (event.touches[0].y + event.touches[1].y) / 2;
      if (!this.tpTwoFinger) {
        this.tpTwoFinger = true;
        this.tpTwoMoved = false;
        this.tpTwoStartMs = Date.now();
        this.tpTwoStartX = avgX;
        this.tpTwoStartY = avgY;
        this.tpLastY = avgY;
      } else if (event.type === TouchType.Move) {
        if (Math.abs(avgX - this.tpTwoStartX) > 6 ||
            Math.abs(avgY - this.tpTwoStartY) > 6) {
          this.tpTwoMoved = true;
        }
        const dy: number = avgY - this.tpLastY;
        if (Math.abs(dy) > 2) {
          const dir: number = this.tpScrollInvert ? 1 : -1;
          this.bridge.sendMouseScroll(dir * Math.round(dy * 3));
        }
        this.tpLastY = avgY;
      } else if (event.type === TouchType.Up) {
        if (!this.tpTwoMoved && Date.now() - this.tpTwoStartMs < 300) {
          this.bridge.sendMouseButton(0x07, 0x03);
          this.bridge.sendMouseButton(0x08, 0x03);
        }
        this.tpTwoFinger = false;
        this.tpSuppressSingle = true;
      }
      return;
    }
    if (this.tpTwoFinger) {
      this.tpTwoFinger = false;
      this.tpSuppressSingle = true;
    }
    if (event.type === TouchType.Down) {
      const touch = event.touches[0];
      const nowMs: number = Date.now();
      const near: boolean = nowMs - this.tpLastTapMs < 350 &&
        Math.abs(touch.x - this.tpLastTapX) < 14 &&
        Math.abs(touch.y - this.tpLastTapY) < 14;
      this.tpTapIsDouble = near && this.tpLastTapMs > 0;
      this.tpLastX = touch.x;
      this.tpLastY = touch.y;
      this.tpStartMs = nowMs;
      this.tpMoved = false;
      this.tpSuppressSingle = false;
    } else if (this.tpSuppressSingle) {
      return;
    } else if (event.type === TouchType.Move) {
      if (event.touches.length === 1) {
        const touch = event.touches[0];
        const dx: number = touch.x - this.tpLastX;
        const dy: number = touch.y - this.tpLastY;
        const jitterLimit: number = this.tpTapIsDouble ? 8 : 0.5;
        if (Math.abs(dx) > jitterLimit || Math.abs(dy) > jitterLimit) {
          this.tpMoved = true;
          const sens: number[] = [0.5, 0.75, 1.0, 1.5, 2.0];
          const level: number = this.touchpadSensitivity < 0 ? 0 :
            (this.touchpadSensitivity > 4 ? 4 : this.touchpadSensitivity);
          const scale: number = 1.8 * sens[level];
          this.bridge.sendMouseMove(Math.round(dx * scale), Math.round(dy * scale));
        }
        this.tpLastX = touch.x;
        this.tpLastY = touch.y;
      }
    } else if (event.type === TouchType.Up) {
      const heldMs: number = Date.now() - this.tpStartMs;
      if (!this.tpMoved && heldMs >= this.tpLongPressMs) {
        this.bridge.sendMouseButton(0x07, 0x03);
        this.bridge.sendMouseButton(0x08, 0x03);
        this.tpLastTapMs = 0;
      } else if (!this.tpMoved && heldMs < 300) {
        this.bridge.sendMouseButton(0x07, 0x01);
        this.bridge.sendMouseButton(0x08, 0x01);
        if (this.tpTapIsDouble) {
          this.tpLastTapMs = 0;
        } else {
          this.tpLastTapMs = Date.now();
          this.tpLastTapX = this.tpLastX;
          this.tpLastTapY = this.tpLastY;
        }
      } else {
        this.tpLastTapMs = 0;
      }
      if (!this.smartMouse && this.tpMoved && heldMs > 600) {
        this.showControls = true;
        this.scheduleHideControls();
      }
    }
  }

  pageTransition() {
    PageTransitionEnter({ duration: 0, curve: Curve.Linear })
    PageTransitionExit({ duration: 0, curve: Curve.Linear })
  }

  private sendPadState(): void {
    this.bridge.sendControllerEvent(this.padFlags, this.padLt, this.padRt,
      this.padLx, this.padLy, this.padRx, this.padRy);
  }

  private setPadFlag(flag: number, down: boolean): void {
    this.padFlags = down ? (this.padFlags | flag) : (this.padFlags & ~flag);
    this.sendPadState();
  }

  handleGamepadKey(code: number, down: boolean): boolean {
    if (!this.connected || !this.gamepadEnabled || this.viewOnly) {
      return false;
    }
    const flip: boolean = this.gamepadFlipFace;
    if (code === 2301) { this.setPadFlag(flip ? 0x2000 : 0x1000, down); return true; }
    if (code === 2302) { this.setPadFlag(flip ? 0x1000 : 0x2000, down); return true; }
    if (code === 2303) { this.setPadFlag(flip ? 0x8000 : 0x4000, down); return true; }
    if (code === 2304) { this.setPadFlag(flip ? 0x8000 : 0x4000, down); return true; }
    if (code === 2305) { this.setPadFlag(flip ? 0x4000 : 0x8000, down); return true; }
    if (code === 2307) { this.setPadFlag(0x0100, down); return true; }
    if (code === 2308) { this.setPadFlag(0x0200, down); return true; }
    if (code === 2309) { this.padLt = down ? 255 : 0; this.sendPadState(); return true; }
    if (code === 2310) { this.padRt = down ? 255 : 0; this.sendPadState(); return true; }
    if (code === 2311) { this.setPadFlag(0x0020, down); return true; }
    if (code === 2312) { this.setPadFlag(0x0010, down); return true; }
    if (code === 2313) { this.setPadFlag(0x0400, down); return true; }
    if (code === 2314) { this.setPadFlag(0x0040, down); return true; }
    if (code === 2315) { this.setPadFlag(0x0080, down); return true; }
    if (code === 2012) { this.setPadFlag(0x0001, down); return true; }
    if (code === 2013) { this.setPadFlag(0x0002, down); return true; }
    if (code === 2014) { this.setPadFlag(0x0004, down); return true; }
    if (code === 2015) { this.setPadFlag(0x0008, down); return true; }
    return false;
  }

  private resetPadState(): void {
    this.padFlags = 0;
    this.padLt = 0;
    this.padRt = 0;
    this.padLx = 0;
    this.padLy = 0;
    this.padRx = 0;
    this.padRy = 0;
  }

  private releaseHeldKeys(): void {
    // A release routed to a local editor will never reach the host.
    this.swipeEscapeUp?.();
    if (this.mappedDown.size > 0) { this.cancelScreenTouches(); }
    this.heldKeys.forEach((key: number) => this.bridge.sendKeyboard(0x8000 | key, 0x04, 0, 0));
    this.heldKeys.clear();
  }

  private textPanelVisible(): boolean {
    return this.connected && this.viewportWidth > 0 && this.mappingStep === 0 &&
      this.showControls && this.openOperation && this.operationSection === '文字传输';
  }

  private keepKeysLocal(): boolean {
    return this.exiting || this.pageHidden || this.leftToBackground || this.viewOnly || this.textPanelVisible() ||
      (this.keyboardOpen && this.editingLocalText);
  }

  private handleDesktopKey(event: KeyEvent): boolean {
    const key = desktopKey(event.keyCode);
    if (!this.connected || this.viewOnly || key === 0) {
      return false;
    }
    const down = event.type === KeyType.Down;
    if (down && key === 0x1B) { this.swipeEscapeUp?.(); }
    if (this.mappingStep === 2 && this.mappingTarget !== undefined) {
      if (down) {
        this.touchBindings.set(key, this.mappingTarget);
        this.mappedCount = this.touchBindings.size;
        this.mappingStep = 3;
      }
      return true;
    }
    if (this.mappingStep === 3) {
      if (!down) { this.mappingStep = 0; }
      return true;
    }
    const mapping = this.keyMappingEnabled ? this.touchBindings.get(key) : undefined;
    if (mapping !== undefined) {
      if (down === this.mappedDown.has(key)) { return true; }
      if (this.bridge.sendScreenTouch(down ? 1 : 2, 256 + key, mapping.x, mapping.y) === 0) {
        if (down) { this.mappedDown.add(key); }
        else { this.mappedDown.delete(key); }
      } else if (down) {
        this.keyMappingEnabled = false;
        promptAction.showToast({ message: '被控电脑不支持触控映射' });
      }
      return true;
    }
    if (down) {
      this.heldKeys.add(key);
    } else {
      this.heldKeys.delete(key);
    }
    const shift = this.heldKeys.has(0xA0) || this.heldKeys.has(0xA1);
    const ctrl = this.heldKeys.has(0xA2) || this.heldKeys.has(0xA3);
    const alt = this.heldKeys.has(0xA4) || this.heldKeys.has(0xA5);
    const meta = this.heldKeys.has(0x5B) || this.heldKeys.has(0x5C);
    const modifiers = (shift ? 1 : 0) | (ctrl ? 2 : 0) | (alt ? 4 : 0) | (meta ? 8 : 0);
    this.bridge.sendKeyboard(0x8000 | key, down ? 0x03 : 0x04, modifiers, 0);
    return true;
  }

  private setDesktopLeft(down: boolean): void {
    if (this.desktopLeftDown === down) { return; }
    this.desktopLeftDown = down;
    this.bridge.sendMouseButton(down ? 0x07 : 0x08, 1);
  }

  private resetDesktopMouse(): void {
    this.setDesktopLeft(false);
    this.convertedWheelId = -1;
    this.desktopMouseX = -100;
    this.desktopMouseY = -100;
    this.wheelRemainderX = 0;
    this.wheelRemainderY = 0;
  }

  private handleConvertedMouse(event: TouchEvent): boolean {
    if (!this.connected || this.exiting) { return false; }
    const touch = event.changedTouches[0];
    // Some tablet builds deliver the left button only as a mouse-tool touch.
    if (event.source === SourceType.Mouse || event.sourceTool === SourceTool.MOUSE ||
      event.sourceTool === SourceTool.TOUCHPAD) {
      if (touch && this.videoWidthVp > 0 && this.videoHeightVp > 0) {
        this.bridge.sendMousePosition(touch.x, touch.y, this.videoWidthVp, this.videoHeightVp);
      }
      if (event.type === TouchType.Down) { this.setDesktopLeft(true); }
      if (event.type === TouchType.Up || event.type === TouchType.Cancel) { this.setDesktopLeft(false); }
      return true;
    }
    // MatePad 7.0 also synthesizes a finger swipe at the pointer on each
    // wheel turn. It reports pressure 3, outside the normal touch range 0..1.
    // Check the pointer origin too, never classify by duration or speed.
    if (event.type === TouchType.Down && touch) {
      if (this.convertedWheelId === touch.id) { this.convertedWheelId = -1; }
      if (event.sourceTool !== SourceTool.Finger || !(event.pressure > 1) ||
        Math.abs(touch.x - this.desktopMouseX) > 1 || Math.abs(touch.y - this.desktopMouseY) > 1) {
        return false;
      }
      this.convertedWheelId = touch.id;
      this.convertedWheelY = touch.y;
      this.convertedWheelDistance = 0;
      this.convertedWheelSteps = 0;
      return true;
    }
    if (this.convertedWheelId < 0) { return false; }
    if (event.type === TouchType.Cancel) { this.convertedWheelId = -1; return true; }
    if (!touch || touch.id !== this.convertedWheelId) { return false; }
    // A detent becomes a 24 vp animation. Send a complete Windows tick
    // early rather than waiting for the 180 ms animation to settle. Keep
    // the peak count so a small easing correction cannot reverse a tick.
    const delta = touch.y - this.convertedWheelY;
    this.convertedWheelY = touch.y;
    if (delta * this.convertedWheelDistance < 0 && Math.abs(delta) > 1) {
      this.convertedWheelDistance = 0;
      this.convertedWheelSteps = 0;
    }
    this.convertedWheelDistance += delta;
    const steps = Math.floor((Math.abs(this.convertedWheelDistance) + 20) / 24);
    if (steps > this.convertedWheelSteps) {
      const sign = this.convertedWheelDistance < 0 ? -1 : 1;
      for (let i = this.convertedWheelSteps; i < steps; i++) {
        this.bridge.sendMouseScroll((this.scrollInvert ? -120 : 120) * sign);
      }
      this.convertedWheelSteps = steps;
    }
    if (event.type === TouchType.Up) { this.convertedWheelId = -1; }
    return true;
  }

  private handleDesktopMouse(event: MouseEvent): void {
    if (!this.connected || this.viewOnly || this.pageHidden || this.exiting ||
      this.videoWidthVp < 1 || this.videoHeightVp < 1) {
      return;
    }
    if (event.action === MouseAction.LEAVE_WINDOW || event.action === MouseAction.CANCEL) {
      this.resetDesktopMouse();
      return;
    }
    this.desktopMouseX = event.x;
    this.desktopMouseY = event.y;
    const x = Math.min(this.videoWidthVp - 1, Math.max(0, event.x));
    const y = Math.min(this.videoHeightVp - 1, Math.max(0, event.y));
    this.bridge.sendMousePosition(x, y, this.videoWidthVp, this.videoHeightVp);
    const button = event.button === MouseButton.Left ? 1 : event.button === MouseButton.Middle ? 2 :
      event.button === MouseButton.Right ? 3 : event.button === MouseButton.Back ? 4 :
      event.button === MouseButton.Forward ? 5 : 0;
    if (button !== 0 && (event.action === MouseAction.Press || event.action === MouseAction.Release)) {
      if (button === 1) { this.setDesktopLeft(event.action === MouseAction.Press); }
      else { this.bridge.sendMouseButton(event.action === MouseAction.Press ? 0x07 : 0x08, button); }
    }
  }

  private handleDesktopScroll(event: AxisEvent): void {
    if (!this.connected || this.viewOnly || this.pageHidden || this.exiting || event.action === AxisAction.CANCEL) { return; }
    if (event.action === AxisAction.END) { return; }
    // A conventional wheel notch is 15 degrees / 120 Windows scroll units.
    // Keep the smaller touchpad deltas and carry fractions between updates.
    const scale = event.sourceTool === SourceTool.TOUCHPAD ? 1 : 8;
    this.sendWheelDelta(event.getHorizontalAxisValue() * scale, -event.getVerticalAxisValue() * scale);
  }

  private sendWheelDelta(dx: number, dy: number): void {
    if (!Number.isFinite(dx) || !Number.isFinite(dy)) { return; }
    const direction = this.scrollInvert ? -1 : 1;
    const x = Math.max(-32767, Math.min(32767, dx * direction + this.wheelRemainderX));
    const y = Math.max(-32767, Math.min(32767, dy * direction + this.wheelRemainderY));
    const sx = Math.round(x);
    const sy = Math.round(y);
    this.wheelRemainderX = x - sx;
    this.wheelRemainderY = y - sy;
    if (sy !== 0) { this.bridge.sendMouseScroll(sy); }
    if (sx !== 0) { this.bridge.sendMouseScroll(sx, true); }
  }

  private toggleViewOnly(): void {
    const enabled = !this.viewOnly;
    if (enabled) { this.swipeEscapeUp?.(); }
    if (enabled) { this.voice?.stop(); }
    if (enabled) { this.resetDesktopMouse(); }
    this.bridge.setViewOnly(enabled);
    this.viewOnly = enabled;
    if (!enabled) { return; }
    this.resetTransientInput();
    this.mouseExpanded = false;
    this.heldKeys.clear();
    this.screenTouches.clear();
    this.mappedDown.clear();
    this.closeWheel();
    this.resetPadState();
  }

  private surfaceWidth(): Length {
    if (this.stretchVideo || this.viewportWidth <= 0 || this.viewportHeight <= 0) {
      return '100%';
    }
    return Math.min(this.viewportWidth, this.viewportHeight * this.videoAspect);
  }

  private surfaceHeight(): Length {
    if (this.stretchVideo || this.viewportWidth <= 0 || this.viewportHeight <= 0) {
      return '100%';
    }
    return Math.min(this.viewportHeight, this.viewportWidth / this.videoAspect);
  }

  private overlayPosition(value: number, viewport: number, size: number): number {
    return Math.max(8, Math.min(value, viewport - size - 8));
  }

  private mouseLeft(): number {
    return this.overlayPosition(this.mouseX < 0 ? this.viewportWidth - 108 : this.mouseX, this.viewportWidth, 46);
  }

  private mouseTop(): number {
    return this.overlayPosition(this.mouseY < 0 ? this.viewportHeight / 2 - 23 : this.mouseY, this.viewportHeight, 46);
  }

  private largeMouseLeft(): number {
    const limit = this.viewportWidth - (this.showControls ? 239 : 146);
    return this.overlayPosition(Math.min(this.mouseLeft(), limit), this.viewportWidth, 138);
  }

  private largeMouseTop(): number {
    return this.overlayPosition(this.mouseTop(), this.viewportHeight, 126);
  }

  private wheelPadLeft(): number {
    return this.overlayPosition(this.largeMouseLeft() + 53.5 - 60, this.viewportWidth, 138);
  }

  private wheelPadTop(): number {
    return this.overlayPosition(this.largeMouseTop() + 28.5 - 60, this.viewportHeight, 120);
  }

  private targetX(): number {
    const left = (this.viewportWidth - this.videoWidthVp) / 2;
    const x = this.largeMouseLeft() - 18;
    return Math.max(left, Math.min(x, left + this.videoWidthVp - 1));
  }

  private targetY(): number {
    const top = (this.viewportHeight - this.videoHeightVp) / 2;
    const y = this.largeMouseTop() + 7;
    return Math.max(top, Math.min(y, top + this.videoHeightVp - 1));
  }

  private sendPointerPosition(): void {
    const left = (this.viewportWidth - this.videoWidthVp) / 2;
    const top = (this.viewportHeight - this.videoHeightVp) / 2;
    this.bridge.sendMousePosition(this.targetX() - left, this.targetY() - top, this.videoWidthVp, this.videoHeightVp);
  }

  private beginMouseDrag(): void {
    this.dragX = this.largeMouseLeft();
    this.dragY = this.largeMouseTop();
  }

  private moveMousePanel(event: GestureEvent): void {
    const rail = this.showControls ? 93 : 0;
    this.mouseX = this.overlayPosition(this.dragX + event.offsetX, this.viewportWidth - rail, 138);
    this.mouseY = this.overlayPosition(this.dragY + event.offsetY, this.viewportHeight, 126);
    this.sendPointerPosition();
  }

  private remoteClick(button: number): void {
    this.sendPointerPosition();
    this.bridge.sendMouseButton(0x07, button);
    this.bridge.sendMouseButton(0x08, button);
  }

  private endWheelTouch(): void {
    if (this.wheelDelay >= 0) {
      clearTimeout(this.wheelDelay);
      this.wheelDelay = -1;
    }
    if (this.wheelRepeat >= 0) {
      clearInterval(this.wheelRepeat);
      this.wheelRepeat = -1;
    }
    this.wheelTouchId = -1;
    this.wheelDotX = 0;
    this.wheelDotY = 0;
    if (this.wheelOpen) { this.drawWheelPad(); }
  }

  private closeWheel(): void {
    this.endWheelTouch();
    this.wheelOpen = false;
  }

  private dragWheel(x: number, y: number): void {
    const dx = x - this.wheelOriginX;
    const dy = y - this.wheelOriginY;
    const vertical = Math.abs(dy) >= Math.abs(dx);
    const displacement = vertical ? dy : dx;
    const distance = Math.max(-38, Math.min(38, displacement));
    this.wheelDotX = vertical ? 0 : distance;
    this.wheelDotY = vertical ? distance : 0;
    this.drawWheelPad();
    if (this.wheelRepeat < 0 && Math.abs(distance) >= 6) {
      this.sendPointerPosition();
      this.scrollDirection();
      this.wheelRepeat = setInterval(() => { this.scrollDirection(); }, 48);
    }
  }

  private scrollDirection(): void {
    if (!this.connected || this.viewOnly) { this.closeWheel(); return; }
    const distance = this.wheelDotX || this.wheelDotY;
    if (Math.abs(distance) < 6) { return; }
    const amount = Math.round(distance * 3);
    const vertical = this.wheelDotY !== 0;
    this.bridge.sendMouseScroll(vertical ? (this.scrollInvert ? amount : -amount) : amount, !vertical);
  }

  private handleWheelTouch(event: TouchEvent, onPad: boolean): void {
    if (event.type === TouchType.Cancel) { this.endWheelTouch(); return; }
    if (event.type === TouchType.Down && this.wheelTouchId < 0) {
      const touch = event.changedTouches[0];
      if (touch === undefined) { return; }
      this.wheelTouchId = touch.id;
      this.wheelOriginX = touch.windowX;
      this.wheelOriginY = touch.windowY;
      if (!onPad) {
        this.wheelDelay = setTimeout(() => { this.wheelDelay = -1; this.wheelOpen = true; }, 380);
      }
      return;
    }
    if (event.type === TouchType.Up && event.changedTouches.some((touch: TouchObject) => touch.id === this.wheelTouchId)) {
      this.endWheelTouch();
      return;
    }
    if (event.type !== TouchType.Move) { return; }
    const touch = event.touches.find((item: TouchObject) => item.id === this.wheelTouchId);
    if (touch === undefined) { return; }
    if (this.wheelOpen) {
      this.dragWheel(touch.windowX, touch.windowY);
    } else if (Math.hypot(touch.windowX - this.wheelOriginX, touch.windowY - this.wheelOriginY) > 9) {
      this.endWheelTouch();
    }
  }

  private drawWheelPad(): void {
    const canvas = this.wheelCanvas;
    canvas.clearRect(0, 0, 120, 120);
    canvas.beginPath();
    canvas.moveTo(50, 2);
    canvas.lineTo(70, 2);
    canvas.quadraticCurveTo(79, 2, 79, 11);
    canvas.lineTo(79, 32);
    canvas.quadraticCurveTo(79, 41, 88, 41);
    canvas.lineTo(109, 41);
    canvas.quadraticCurveTo(118, 41, 118, 50);
    canvas.lineTo(118, 70);
    canvas.quadraticCurveTo(118, 79, 109, 79);
    canvas.lineTo(88, 79);
    canvas.quadraticCurveTo(79, 79, 79, 88);
    canvas.lineTo(79, 109);
    canvas.quadraticCurveTo(79, 118, 70, 118);
    canvas.lineTo(50, 118);
    canvas.quadraticCurveTo(41, 118, 41, 109);
    canvas.lineTo(41, 88);
    canvas.quadraticCurveTo(41, 79, 32, 79);
    canvas.lineTo(11, 79);
    canvas.quadraticCurveTo(2, 79, 2, 70);
    canvas.lineTo(2, 50);
    canvas.quadraticCurveTo(2, 41, 11, 41);
    canvas.lineTo(32, 41);
    canvas.quadraticCurveTo(41, 41, 41, 32);
    canvas.lineTo(41, 11);
    canvas.quadraticCurveTo(41, 2, 50, 2);
    canvas.closePath();
    canvas.fillStyle = '#EB181A1E';
    canvas.fill();
    canvas.strokeStyle = '#E4E5E6';
    canvas.lineWidth = 2;
    canvas.stroke();
    canvas.fillStyle = '#D0D1D4';
    canvas.textAlign = 'center';
    canvas.textBaseline = 'middle';
    canvas.font = '17px sans-serif';
    canvas.fillText('▴', 60, 13);
    canvas.fillText('▾', 60, 107);
    canvas.fillText('◂', 13, 60);
    canvas.fillText('▸', 107, 60);
    canvas.beginPath();
    canvas.arc(60 + this.wheelDotX, 60 + this.wheelDotY, 15, 0, 2 * Math.PI);
    canvas.fillStyle = '#FF984D';
    canvas.fill();
    canvas.strokeStyle = '#FFFFFF';
    canvas.stroke();
  }

  private scrollWheel(amount: number): void {
    this.sendPointerPosition();
    this.bridge.sendMouseScroll(amount);
  }

  private windowsShortcut(key: number): void {
    this.bridge.sendKeyboard(0x805B, 0x03, 0x08, 0);
    this.bridge.sendKeyboard(0x8000 | key, 0x03, 0x08, 0);
    this.bridge.sendKeyboard(0x8000 | key, 0x04, 0x08, 0);
    this.bridge.sendKeyboard(0x805B, 0x04, 0, 0);
  }

  private exitRemote(): void {
    if (this.exiting) { return; }
    this.endResume();
    this.exiting = true;
    this.requestStop();
    this.exitFullscreen();
    this.scheduleExitBack(180);
  }

  private scheduleExitBack(delay: number): void {
    const epoch = this.streamEpoch;
    setTimeout(() => {
      // aboutToDisappear invalidates the epoch if another route already won.
      if (this.exiting && epoch === this.streamEpoch) { router.back(); }
    }, delay);
  }

  private async startSmallWindow(): Promise<void> {
    if (this.pipStarting || this.pip !== undefined || this.pageHidden || this.exiting || !this.connected) { return; }
    this.voice?.stop();
    const request = ++this.pipRequest;
    const epoch = this.streamEpoch;
    this.pipStarting = true;
    try {
      if (!PiPWindow.isPiPEnabled()) { throw new Error('PiP unavailable'); }
      const controller = await PiPWindow.create({
        context: getContext(this),
        componentController: this.xController,
        templateType: PiPWindow.PiPTemplateType.VIDEO_PLAY,
        contentWidth: Math.max(1, Math.round(this.videoWidthVp)),
        contentHeight: Math.max(1, Math.round(this.videoHeightVp))
      });
      if (request !== this.pipRequest) { return; }
      if (this.exiting || epoch !== this.streamEpoch || !this.connected) {
        this.finishSmallWindow();
        return;
      }
      controller.on('stateChange', (state: PiPWindow.PiPState) => {
        if (state === PiPWindow.PiPState.STOPPED && request === this.pipRequest) {
          this.finishSmallWindow();
        }
      });
      this.pip = controller;
      await controller.startPiP();
      if (request !== this.pipRequest) { return; }
      if (this.exiting || epoch !== this.streamEpoch || !this.connected) {
        this.stopSmallWindow();
        return;
      }
      this.pipStarting = false;
      this.closeControls();
    } catch (_) {
      if (request !== this.pipRequest) { return; }
      this.finishSmallWindow();
      if (!this.pageHidden && !this.exiting && epoch === this.streamEpoch) {
        promptAction.showToast({ message: '当前无法打开系统小窗' });
      }
    }
  }

  private finishSmallWindow(): void {
    const request = ++this.pipRequest;
    this.pip = undefined;
    this.pipStarting = false;
    if (!this.pageHidden || this.exiting) { return; }
    // Restoring the full window may deliver STOPPED just before onPageShow.
    // A dismissed or failed PiP must not keep an invisible stream alive.
    setTimeout(() => {
      if (request === this.pipRequest) { this.pauseHiddenStream(); }
    }, 250);
  }

  private stopSmallWindow(): void {
    const controller = this.pip;
    if (controller !== undefined || this.pipStarting) { this.finishSmallWindow(); }
    if (controller !== undefined) { controller.stopPiP().catch(() => {}); }
  }

  private rotateRemote(): void {
    const portrait = !this.rotatePortrait;
    window.getLastWindow(getContext(this)).then((win: window.Window) =>
      win.setPreferredOrientation(portrait ? window.Orientation.PORTRAIT : window.Orientation.LANDSCAPE))
      .then(() => { this.rotatePortrait = portrait; })
      .catch(() => { promptAction.showToast({ message: '当前窗口无法旋转' }); });
  }

  private tapKeyboard(key: number, mods: number = this.keyboardMods): void {
    if (!this.connected || this.viewOnly) { return; }
    const temporary: StreamKey[] = [];
    for (const modifier of keyboardModifiers) {
      if ((mods & modifier.modifier) && !this.heldKeys.has(modifier.code) && !this.heldKeys.has(modifier.code + 1)) {
        this.bridge.sendKeyboard(0x8000 | modifier.code, 0x03, mods, 0);
        temporary.push(modifier);
      }
    }
    this.bridge.sendKeyboard(0x8000 | key, 0x03, mods, 0);
    this.bridge.sendKeyboard(0x8000 | key, 0x04, mods, 0);
    for (let i = temporary.length - 1; i >= 0; i--) {
      this.bridge.sendKeyboard(0x8000 | temporary[i].code, 0x04, 0, 0);
    }
    if (!this.keyboardChord) { this.keyboardMods = 0; }
  }

  private panelWidth(): number {
    return Math.min(405, Math.max(250, this.viewportWidth * 0.32));
  }

  private closeControls(): void {
    if (this.controlsTimer >= 0) { clearTimeout(this.controlsTimer); this.controlsTimer = -1; }
    this.openOperation = false;
    this.operationSection = '';
    this.showControls = false;
  }

  private resetTransientInput(): void {
    this.editingLocalText = false;
    this.keyboardOpen = false;
    this.keyboardText = '';
    this.keyboardMods = 0;
    this.mappingStep = 0;
    this.mappingTarget = undefined;
    this.cancelPointerGesture();
  }

  private cancelPointerGesture(): void {
    // A late finger-up after resume must not finish the old gesture on
    // the new desktop. Release an active drag while the old stream is live.
    if (this.absDragging && this.connected && !this.exiting && !this.viewOnly) {
      this.bridge.sendMouseButton(0x08, 0x01);
    }
    this.singleFingerDown = false;
    this.absDragging = false;
    this.absLastTapMs = 0;
    this.lastScrollY = 0;
    this.tpLastTapMs = 0;
    this.tpTwoFinger = false;
    this.tpSuppressSingle = true;
  }

  @Builder
  operationMark() {
    Column({ space: 3 }) {
      Row() {
        Circle({ width: 4, height: 4 }).fill('#DEDCE0').margin({ left: 2 })
      }.width(20).height(8).justifyContent(FlexAlign.Start).borderRadius(4).border({ width: 1.5, color: '#DEDCE0' })
      Row() {
        Circle({ width: 4, height: 4 }).fill('#DEDCE0').margin({ right: 2 })
      }.width(20).height(8).justifyContent(FlexAlign.End).borderRadius(4).border({ width: 1.5, color: '#DEDCE0' })
    }.width(23).height(21).justifyContent(FlexAlign.Center).hitTestBehavior(HitTestMode.None)
  }

  @Builder
  railAction(icon: string, label: string, enabled: boolean, run: () => void) {
    Column({ space: 4 }) {
      if (label === '操作') { this.operationMark() }
      else { Text(icon).fontSize(23).fontColor('#F6F2ED') }
      Text(label).fontSize(11).fontColor('#F6F2ED').textAlign(TextAlign.Center)
    }
    .width('100%').layoutWeight(1).justifyContent(FlexAlign.Center)
    .id('stream-rail-' + label).accessibilityText(label).enabled(enabled).opacity(enabled ? 1 : 0.42).onClick(run)
  }

  @Builder
  operationTile(icon: string, label: string, active: boolean, run: () => void) {
    Column({ space: 4 }) {
      Text(icon).fontSize(23).fontColor(Color.White)
      Text(label).fontSize(11).fontColor(Color.White).textAlign(TextAlign.Center)
    }
    .width(68).height(68).justifyContent(FlexAlign.Center)
    .backgroundColor(active ? '#B94812' : '#525055').borderRadius(12)
    .accessibilityText(label).onClick(run)
  }

  @Builder
  operationSwitch(label: string, checked: boolean, change: (enabled: boolean) => void) {
    Row() {
      Text(label).fontSize(15).fontColor(Color.White).layoutWeight(1)
      Toggle({ type: ToggleType.Switch, isOn: checked }).selectedColor('#D96325')
        .accessibilityText(label).onChange(change)
    }
    .width('100%').padding({ top: 10, bottom: 10, left: 12, right: 12 })
  }

  @Builder
  operationLink(label: string, action: () => void) {
    Row() {
      Text(label).fontSize(15).fontColor(Color.White).layoutWeight(1)
      Text('›').fontSize(20).fontColor('#F8C5A7')
    }.width('100%').padding(12).onClick(action)
  }

  private editQuality(): void {
    this.editSize = this.streamWidth + '×' + this.streamHeight;
    this.editFps = this.streamFps;
    this.editKbps = this.streamBitrate;
    this.editAuto = this.liveRateControl;
  }

  private applyQuality(): void {
    if (!this.connected || this.exiting || this.starting || !this.activeIdentity || this.resumeTimer >= 0) { return; }
    const size = this.editSize.split('×');
    if (this.editSize !== this.streamWidth + '×' + this.streamHeight) {
      this.streamWidth = Number(size[0]);
      this.streamHeight = Number(size[1]);
      AppStorage.set('resPreset', '');
    }
    this.streamFps = this.editFps;
    this.streamBitrate = this.editKbps;
    this.liveRateControl = this.editAuto;
    this.closeControls();
    this.cancelScreenTouches();
    this.closeWheel();
    this.releaseHeldKeys();
    this.stopStatsPolling();
    this.resumeIdentity = this.activeIdentity;
    this.connected = false;
    this.statusText = '正在应用画质设置并重连…';
    this.requestStop();
    this.resumeStarted = Date.now();
    this.backgroundAt = this.resumeStarted;
    this.renewingTunnel = false;
    this.armResumeTimeout(this.streamEpoch, 8000, true);
    this.resumeDesktop(this.streamEpoch);
  }

  @Builder
  qualitySizes(options: string[]) {
    Row({ space: 4 }) {
      ForEach(options, (size: string) => {
        Button(size).layoutWeight(1).height(34).fontSize(12).fontColor(Color.White).padding(0)
          .focusable(false)
          .backgroundColor(this.editSize === size ? '#B94812' : '#37353B')
          .onClick(() => { this.editSize = size; })
      })
    }.width('100%')
  }

  @Builder
  qualityControls() {
    Column({ space: 9 }) {
      Text('分辨率  ' + this.editSize).fontSize(14).fontColor(Color.White)
      this.qualitySizes(['1280×720', '1920×1080', '2560×1440'])
      this.qualitySizes(['1280×800', '1920×1200', '2560×1600'])
      Row() {
        Text('帧率').fontSize(14).fontColor(Color.White).layoutWeight(1)
        Select([{ value: '30 FPS' }, { value: '60 FPS' }, { value: '90 FPS' },
          { value: '120 FPS' }, { value: '144 FPS' }])
          .focusable(false)
          .value(this.editFps.toString() + ' FPS')
          .selected([30, 60, 90, 120, 144].indexOf(this.editFps))
          .height(36).borderRadius(18).backgroundColor('#37353B').fontColor(Color.White)
          .selectedOptionBgColor('#B94812').selectedOptionFontColor(Color.White)
          .onSelect((index: number) => { this.editFps = [30, 60, 90, 120, 144][index]; })
      }.width('100%')
      Text((this.editAuto ? '码率上限  ' : '固定码率  ') + (this.editKbps / 1000).toString() + ' Mbps')
        .fontSize(14).fontColor(Color.White)
      Slider({ value: this.editKbps, min: 5000, max: 150000, step: 1000 }).width('100%')
        .focusable(false)
        .selectedColor('#F88948').onChange((value: number) => { this.editKbps = value; })
      this.operationSwitch('动态码率', this.editAuto, (value: boolean) => { this.editAuto = value; })
      Text(this.editAuto ? '支持的主机会在弱网时降低码率，网络恢复后逐步调高。' : '按设定的目标码率串流。')
        .fontSize(12).fontColor('#E4DFDE')
      Button('应用并重连').width('100%').height(40).backgroundColor('#B94812').fontColor(Color.White)
        .focusable(false)
        .enabled(this.connected && (this.editSize !== this.streamWidth + '×' + this.streamHeight ||
          this.editFps !== this.streamFps || this.editKbps !== this.streamBitrate || this.editAuto !== this.liveRateControl))
        .onClick(() => this.applyQuality())
    }.width('100%').alignItems(HorizontalAlign.Start).padding(10)
  }

  private voiceEligible(): boolean {
    return this.connected && !this.viewOnly && !this.exiting && !this.pageHidden && !this.leftToBackground &&
      !this.pipStarting && this.pip === undefined && this.address === MoonBridgeService.DIRECT_HOST &&
      !this.bridge.directIroh && this.guestCurrent() && AppStorage.get<boolean>('voiceForeground') === true;
  }

  private startVoice(mode: number): void {
    if (!this.voiceEligible() || !this.voice || this.voicePhase !== VoicePhase.Idle) { return; }
    try {
      const tunnel = JSON.parse(this.bridge.directPoll()) as ResumeTunnelState;
      if (tunnel.State !== 'connected' || (tunnel.Value ?? '').toLowerCase().includes('iroh')) {
        this.voiceNotice = '请使用原生直连建立远控后再试。';
        return;
      }
    } catch (error) {
      this.voiceNotice = '未找到可用的原生直连会话。';
      return;
    }
    const generation = this.bridge.directGeneration;
    this.voiceTimer = setInterval(() => {
      this.voice?.tick(this.voiceEligible() && generation === this.bridge.directGeneration);
    }, 200);
    this.voice.request(mode, async (): Promise<boolean> => {
      const manager = abilityAccessCtrl.createAtManager();
      const result = await manager.requestPermissionsFromUser(getContext(this), ['ohos.permission.MICROPHONE']);
      return result.authResults.length === 1 && result.authResults[0] === 0;
    }, () => this.voiceEligible() && generation === this.bridge.directGeneration);
  }

  private voiceLabel(): string {
    if (this.voicePhase === VoicePhase.Permission) { return '等待麦克风授权'; }
    if (this.voicePhase === VoicePhase.Connecting) { return '等待电脑确认'; }
    if (this.voicePhase === VoicePhase.Muted) { return '麦克风已静音'; }
    return this.voiceMode === 1 ? '语音通话中' : '正在共享麦克风';
  }

  @Builder
  voiceButtons() {
    Row({ space: 8 }) {
      Circle({ width: 7, height: 7 }).fill(this.voicePhase === VoicePhase.Active ? '#FF7558' : '#FFCB85')
      Text(this.voiceLabel()).fontSize(13).fontColor(Color.White)
      if (this.voicePhase === VoicePhase.Active || this.voicePhase === VoicePhase.Muted) {
        Button(this.voicePhase === VoicePhase.Muted ? '取消静音' : '静音')
          .fontSize(12).height(34).fontColor(Color.White).backgroundColor('#55545A').focusable(false)
          .onClick(() => { this.voice?.toggleMute(); })
      }
      Button(this.voicePhase === VoicePhase.Connecting || this.voicePhase === VoicePhase.Permission ? '取消' : '结束')
        .height(34).fontSize(12).backgroundColor('#B32E29').fontColor(Color.White).focusable(false)
        .onClick(() => { this.voice?.stop(); })
    }.padding({ left: 12, right: 6, top: 6, bottom: 6 }).backgroundColor('#F029282D').borderRadius(23)
  }

  @Builder
  voiceOptions() {
    Column({ space: 12 }) {
      if (this.viewOnly) {
        Text('仅观看期间不共享麦克风。').fontColor('#FAD5BD').fontSize(13)
      } else if (this.address === MoonBridgeService.DIRECT_HOST && this.bridge.directIroh) {
        Text('iroh 实验连接暂不支持语音。请用电脑「邀请连接」中的二维码或连接码重新连接。')
          .fontColor('#FAD5BD').fontSize(13)
      } else if (this.address !== MoonBridgeService.DIRECT_HOST) {
        Text('语音功能需要用连接码或二维码建立原生直连。').fontColor('#FAD5BD').fontSize(13)
      } else if (this.voicePhase !== VoicePhase.Idle) {
        this.voiceButtons()
        Text('桌面声音已临时暂停。结束语音后恢复之前的声音设置。').fontColor('#EBE7E5').fontSize(12)
      } else {
        Text('先在电脑的邀请窗口允许一次语音，再连接这台电脑。').fontSize(13).fontColor('#FFE2CC')
        Button('语音通话').width('100%').height(40).fontSize(15).backgroundColor('#B94812')
          .focusable(false).onClick(() => this.startVoice(1))
        Text('和电脑旁的人双向交谈。建议双方戴耳机。').fontSize(12).fontColor('#EFEBE9')
        Button('远程麦克风').width('100%').height(40).fontSize(15).backgroundColor('#353338')
          .focusable(false).onClick(() => this.startVoice(2))
        Text('只把本机语音送到电脑。在会议软件中选择 LinkDesk 提示的虚拟麦克风。')
          .fontSize(12).fontColor('#EFEBE9')
        if (this.voiceNotice.length > 0) {
          Text(this.voiceNotice).fontColor('#FFD099').fontSize(13)
        }
      }
      Text('离开前台、进入仅观看或断线时自动结束。').fontColor('#DFDBDA').fontSize(12)
    }.width('100%').padding(12).alignItems(HorizontalAlign.Start)
  }

  @Builder
  operationPanel() {
    Scroll() {
      Column({ space: 12 }) {
        Text(this.viewOnly ? '◈  仅观看' : '◈  远程控制').fontColor('#FFA66E').fontSize(13)
        Scroll() {
          Row({ space: 7 }) {
            this.operationTile('⇥', '退出远控', false, () => this.exitRemote())
            this.operationTile('⟳', '旋转屏幕', false, () => this.rotateRemote())
            this.operationTile(this.muted ? '♩' : '♫', '声音', !this.muted, () => {
              if (this.voicePhase !== VoicePhase.Idle) {
                promptAction.showToast({ message: '语音期间已暂停桌面声音。' });
                return;
              }
              this.muted = !this.muted;
              this.bridge.setAudioMuted(this.muted);
            })
            this.operationTile('◉', '仅观看', this.viewOnly, () => this.toggleViewOnly())
            this.operationTile('▣', '小窗模式', this.pip !== undefined, () => { this.startSmallWindow(); })
            this.operationTile('⛶', '全屏窗口', false, () => {
              this.stopSmallWindow();
              this.enterFullscreen();
              this.closeControls();
            })
          }
        }.width('100%').scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off)
        if (this.operationSection.length === 0) {
          Column({ space: 5 }) {
            this.operationSwitch('启用按键映射', this.keyMappingEnabled, (value: boolean) => {
              this.cancelScreenTouches();
              this.keyMappingEnabled = value;
            })
            if (this.keyMappingEnabled) {
              this.operationLink('添加按键映射（' + this.mappedCount + '）', () => {
                this.mappingStep = 1;
                this.closeControls();
              })
              if (this.mappedCount > 0) {
                this.operationLink('清除按键映射', () => {
                  this.cancelScreenTouches(); this.touchBindings.clear(); this.mappedCount = 0;
                })
              }
            }
          }.width('100%').backgroundColor('#4E4C51').borderRadius(12)
          Column() {
            Row({ space: 4 }) {
              Button('屏幕触控').layoutWeight(1).height(39).fontSize(13)
                .backgroundColor(this.touchpadMode ? '#343237' : '#B94812').onClick(() => { this.touchpadMode = false; })
              Button('鼠标指针').layoutWeight(1).height(39).fontSize(13)
                .backgroundColor(this.touchpadMode ? '#B94812' : '#343237').onClick(() => {
                  this.cancelScreenTouches();
                  this.nativeTouchMode = false;
                  this.touchpadMode = true;
                })
            }.width('100%').padding(5)
            if (!this.touchpadMode) {
              this.operationSwitch('平板触控模式', this.nativeTouchMode, (value: boolean) => {
                this.cancelScreenTouches();
                this.nativeTouchMode = value;
              })
            }
            this.operationSwitch('虚拟鼠标', this.virtualMouseEnabled, (value: boolean) => {
              this.closeWheel();
              this.mouseExpanded = false;
              this.virtualMouseEnabled = value;
            })
          }.width('100%').backgroundColor('#4E4C51').borderRadius(12)
          Column() {
            ForEach(['显示', '语音与麦克风', '文字传输', '安全', '外设', '更多', '系统快捷操作'], (item: string) => {
              this.operationLink(item, () => {
                if (item === '显示') { this.editQuality(); }
                this.operationSection = item;
              })
            })
          }.width('100%').backgroundColor('#4E4C51').borderRadius(12)
        } else {
          Column() {
            Row({ space: 9 }) {
              Text('‹').fontSize(23).fontColor('#FFCDAB')
              Text(this.operationSection).fontSize(15).fontWeight(FontWeight.Medium).fontColor(Color.White)
            }.width('100%').padding({ left: 12, right: 12, top: 9, bottom: 9 })
              .id('stream-operation-back')
              .accessibilityText(this.operationSection === '连接质量' ? '返回显示' : '返回操作')
              .onClick(() => {
                this.operationSection = this.operationSection === '连接质量' ? '显示' : '';
              })
            if (this.operationSection === '显示') {
              this.operationLink('连接质量', () => {
                this.qualitySummary = this.streamWindow.summary();
                this.operationSection = '连接质量';
              })
              this.qualityControls()
              this.operationSwitch('铺满画面', this.stretchVideo, (value: boolean) => { this.stretchVideo = value; })
              this.operationSwitch('串流信息', this.showPerf, (value: boolean) => { this.showPerf = value; })
            } else if (this.operationSection === '连接质量') {
              Column({ space: 12 }) {
                Text(this.streamWidth + '×' + this.streamHeight + ' · ' + this.sessionFps + ' FPS 目标')
                  .fontSize(15).fontColor('#FFCDAB')
                Text(this.qualitySummary).fontSize(14).fontColor(Color.White).lineHeight(26)
                  .id('stream-quality-summary')
                Text('每秒采样，保留最近一分钟。P95 表示 95% 的采样不超过该值。网络往返时间只计算网络传输。')
                  .fontSize(12).fontColor('#E6E1DF').lineHeight(18)
                Button('重新统计').height(36).width('100%').fontSize(14).backgroundColor('#37353B')
                  .focusable(false).onClick(() => {
                    this.streamWindow.reset(true);
                    this.qualitySummary = this.streamWindow.summary();
                  })
              }.width('100%').padding(12).alignItems(HorizontalAlign.Start)
            } else if (this.operationSection === '语音与麦克风') {
              this.voiceOptions()
            } else if (this.operationSection === '文字传输') {
              StreamTextPanel({
                direct: this.address === MoonBridgeService.DIRECT_HOST && !this.bridge.directIroh,
                viewOnly: this.viewOnly,
                session: (): number => this.textPanelVisible() && !this.viewOnly && !this.exiting &&
                  !this.leftToBackground && !this.pipStarting && this.pip === undefined &&
                  this.guestCurrent() ? this.streamEpoch : -1,
                localKeys: (active: boolean) => { if (active) { this.releaseHeldKeys(); } }
              })
            } else if (this.operationSection === '安全') {
              this.operationSwitch('仅观看', this.viewOnly, (value: boolean) => {
                if (value !== this.viewOnly) { this.toggleViewOnly(); }
              })
            } else if (this.operationSection === '外设') {
              this.operationSwitch('虚拟手柄', this.gamepadEnabled, (value: boolean) => {
                if (!value) { this.resetPadState(); }
                this.gamepadEnabled = value;
              })
              this.operationSwitch('反向滚动', this.scrollInvert, (value: boolean) => {
                this.scrollInvert = value; this.tpScrollInvert = value;
              })
            } else if (this.operationSection === '更多') {
              this.operationSwitch('网络质量提醒', this.adaptiveBitrate, (value: boolean) => { this.adaptiveBitrate = value; })
              if (this.adaptiveBitrate && this.suggestedRate > 0 && this.streamBitrate === this.sessionBitrate) {
                this.operationLink('下次使用 ' + (this.suggestedRate / 1000).toFixed(1) + ' Mbps', () => {
                  if (this.suggestedRate > 0 && this.streamBitrate === this.sessionBitrate) {
                    this.streamBitrate = this.suggestedRate;
                    promptAction.showToast({ message: '码率已保存，下次连接生效。分辨率和帧率不变' });
                  }
                })
              }
              this.operationSwitch('串流信息', this.showPerf, (value: boolean) => { this.showPerf = value; })
            } else if (!this.viewOnly) {
              this.operationLink('显示桌面', () => this.windowsShortcut(0x44))
              this.operationLink('显示所有窗口', () => this.windowsShortcut(0x09))
              this.operationLink('锁定电脑', () => this.windowsShortcut(0x4C))
            }
          }.width('100%').backgroundColor('#4E4C51').borderRadius(12)
        }
      }.width('100%').alignItems(HorizontalAlign.Start).padding(14)
    }
    .width(this.panelWidth()).height(this.viewportHeight)
    .position({ x: Math.max(0, this.viewportWidth - 60 - this.panelWidth()), y: 0 }).backgroundColor('#F02B292F')
  }

  @Builder
  keyboardButton(item: StreamKey) {
    Button(item.label).layoutWeight(1).height(32).padding(0).fontSize(13).fontColor(Color.White)
      .borderRadius(5).backgroundColor(item.modifier > 0 && (this.keyboardMods & item.modifier) ? '#B94812' : '#333134')
      .onClick(() => {
        if (item.modifier > 0) { this.keyboardMods ^= item.modifier; }
        else { this.tapKeyboard(item.code); }
      })
  }

  @Builder
  streamKeyboard() {
    Column({ space: 5 }) {
      Row({ space: 6 }) {
        ForEach(['输入法', '快捷键', '电脑键盘'], (tab: string, index: number) => {
          Button(tab).layoutWeight(1).height(37).fontSize(14)
            .backgroundColor('#302F34').fontColor(this.keyboardTab === index ? '#FF9E61' : '#E3DFDB')
            .onClick(() => { this.keyboardTab = index; this.keyboardMods = 0; })
        })
        Button('×').width(34).height(34).padding(0).backgroundColor('#535059')
          .id('stream-keyboard-close').accessibilityText('关闭键盘')
          .onClick(() => { this.keyboardOpen = false; this.keyboardMods = 0; })
      }.width('100%')
      if (this.keyboardTab === 0) {
        Row({ space: 6 }) {
          TextInput({ text: this.keyboardText, placeholder: '输入并发送到电脑' })
            .onFocus(() => { this.editingLocalText = true; this.releaseHeldKeys(); })
            .onBlur(() => { this.editingLocalText = false; })
            .onDisAppear(() => { this.editingLocalText = false; })
            .layoutWeight(1).maxLength(1024).onChange((value: string) => { this.keyboardText = value; })
            .onKeyEvent((event: KeyEvent) => { event.stopPropagation(); })
          Button('发送').onClick(() => {
            if (this.keyboardText.length > 0) {
              this.bridge.sendUtf8Text(this.keyboardText);
              this.keyboardText = '';
            }
          })
        }.padding(10)
      } else if (this.keyboardTab === 1) {
        Row({ space: 5 }) {
          Button('复制').onClick(() => this.tapKeyboard(0x43, 2))
          Button('粘贴').onClick(() => this.tapKeyboard(0x56, 2))
          Button('全选').onClick(() => this.tapKeyboard(0x41, 2))
          Button('撤销').onClick(() => this.tapKeyboard(0x5A, 2))
          Button('切换窗口').onClick(() => this.tapKeyboard(0x09, 4))
        }.padding(8)
      } else {
        Row({ space: 5 }) {
          Button('组合键模式').height(32).fontSize(12)
            .backgroundColor(this.keyboardChord ? '#B94812' : '#333134')
            .onClick(() => { this.keyboardChord = !this.keyboardChord; this.keyboardMods = 0; })
          ForEach(keyboardModifiers, (item: StreamKey) => { this.keyboardButton(item) })
        }.width('100%')
        ForEach(this.keyboardPage === 0 ? desktopKeyRows : extraKeyRows, (row: StreamKey[]) => {
          Row({ space: 5 }) {
            ForEach(row, (item: StreamKey) => { this.keyboardButton(item) }, (item: StreamKey) => item.label)
          }.width('100%')
        })
        Button(this.keyboardPage === 0 ? '功能键 ›' : '‹ 字母键').fontSize(10).height(23)
          .backgroundColor('#343237').onClick(() => { this.keyboardPage = 1 - this.keyboardPage; })
      }
    }
    .width('100%').height(this.keyboardTab === 2 ? 272 : 112).padding(6).backgroundColor('#FA222126')
    .position({ x: 0, y: Math.max(0, this.viewportHeight - (this.keyboardTab === 2 ? 272 : 112)) })
  }

  @Builder
  floatingMouse() {
    Stack({ alignContent: Alignment.Top }) {
      Column().width(19).height(25).borderRadius(8).backgroundColor('#FFFFFF').margin({ top: 10 })
      Column().width(2).height(5).borderRadius(1).backgroundColor('#171717').margin({ top: 14 })
    }
      .width(46).height(46).backgroundColor('#DC101010').borderRadius(23)
      .id('stream-mouse-collapsed')
      .accessibilityText('展开虚拟鼠标，可拖动')
      .position({ x: this.mouseLeft(), y: this.mouseTop() })
      .gesture(GestureGroup(GestureMode.Exclusive,
        PanGesture({ fingers: 1, distance: 5 })
          .onActionStart(() => { this.dragX = this.mouseLeft(); this.dragY = this.mouseTop(); })
          .onActionUpdate((event: GestureEvent) => {
            this.mouseX = this.overlayPosition(this.dragX + event.offsetX, this.viewportWidth, 46);
            this.mouseY = this.overlayPosition(this.dragY + event.offsetY, this.viewportHeight, 46);
          }),
        TapGesture().onAction(() => {
          this.cancelScreenTouches();
          this.mouseExpanded = true;
          this.sendPointerPosition();
        })
      ))
  }

  @Builder
  virtualPointer() {
    Stack({ alignContent: Alignment.TopStart }) {
      Path({ width: 20, height: 23, commands: 'M 3 2 L 4 18 L 8 14 L 12 21 L 16 19 L 12 12 L 19 12 Z' })
        .fill('#FFFFFF').stroke('#35383D').strokeWidth(1.35)
        .hitTestBehavior(HitTestMode.None).position({ x: 12, y: 8 })
    }
    .width(38).height(38).id('stream-mouse-pointer').accessibilityText('瞄准位置，可拖动').accessibilityLevel('yes')
    .position({ x: this.targetX() - 15, y: this.targetY() - 10 })
    .gesture(PanGesture({ fingers: 1, distance: 3 })
        .onActionStart(() => this.beginMouseDrag())
        .onActionUpdate((event: GestureEvent) => this.moveMousePanel(event)))
  }

  @Builder
  virtualMouse() {
    Stack({ alignContent: Alignment.TopStart }) {
      Stack({ alignContent: Alignment.TopStart }) {
        Row() {
          this.virtualMouseKey('左键', 1)
          Column().width(2).height('100%').backgroundColor('#94979B')
          this.virtualMouseKey('右键', 3)
        }
        .width('100%').height(69)
        Column().width('100%').height(2).backgroundColor('#94979B')
          .hitTestBehavior(HitTestMode.None).position({ x: 0, y: 69 })
        Column()
          .width('100%').height(48)
          .id('stream-mouse-drag')
          .accessibilityText('拖动虚拟鼠标')
          .position({ x: 0, y: 71 })
          .gesture(PanGesture({ fingers: 1, distance: 3 })
            .onActionStart(() => this.beginMouseDrag())
            .onActionUpdate((event: GestureEvent) => this.moveMousePanel(event)))
        Column({ space: 0 }) {
          this.mouseWheelButton('▴', '上滚', 120)
          this.mouseWheelButton('▾', '下滚', -120)
        }
        .width(29).height(37).borderRadius(8).backgroundColor('#E9EFF6')
        .border({ width: 2, color: '#94979B' }).position({ x: 39, y: 10 })
        .id('stream-mouse-wheel').accessibilityText('滚轮，长按打开四向滚动')
        .onTouch((event: TouchEvent) => { this.handleWheelTouch(event, false); })
        .parallelGesture(PanGesture({ fingers: 1, distance: 4, direction: PanDirection.Vertical })
          .onActionStart(() => { this.wheelOffset = 0; })
          .onActionUpdate((event: GestureEvent) => {
            if (this.wheelOpen) { return; }
            const steps = Math.trunc((event.offsetY - this.wheelOffset) / 10);
            if (steps !== 0) {
              this.wheelOffset += steps * 10;
              this.scrollWheel(-120 * steps);
            }
          }))
        Button('═').fontSize(18).fontColor('#68717B').padding(0)
          .width(29).height(29).borderRadius(8).backgroundColor('#E9EFF6')
          .border({ width: 2, color: '#94979B' }).position({ x: 39, y: 55 })
          .id('stream-mouse-middle')
          .accessibilityText('鼠标中键').onClick(() => { this.remoteClick(2); })
      }
      .width(109).height(121).borderRadius({ topLeft: 40, topRight: 40, bottomLeft: 28, bottomRight: 28 })
      .backgroundColor('#DEE9FB').border({ width: 2, color: '#B2B8C2' }).clip(true)
      Button('×').width(29).height(29).fontSize(21).fontColor(Color.White).backgroundColor('#C63D3D3D')
        .padding(0).position({ x: 109, y: 0 }).id('stream-mouse-close').accessibilityText('收起鼠标')
        .onClick(() => { this.closeWheel(); this.mouseExpanded = false; })
    }
    .width(138).height(126).opacity(this.wheelOpen ? 0 : 1)
    .position({ x: this.largeMouseLeft(), y: this.largeMouseTop() })
  }

  @Builder
  mouseWheelButton(icon: string, label: string, amount: number) {
    Text(icon).fontSize(13).width('100%').layoutWeight(1).textAlign(TextAlign.Center)
      .fontColor('#7F858B').accessibilityText(label).onClick(() => {
        if (!this.wheelOpen) { this.scrollWheel(amount); }
      })
  }

  @Builder
  wheelPad() {
    Stack({ alignContent: Alignment.TopStart }) {
      Canvas(this.wheelCanvas).width(120).height(120).id('stream-wheel-canvas')
        .position({ x: 0, y: 0 }).onReady(() => { this.drawWheelPad(); })
      Button('×').width(29).height(29).fontSize(20).padding(0).fontColor(Color.White).backgroundColor('#C63D3D3D')
        .position({ x: 109, y: 0 }).id('stream-wheel-close').accessibilityText('关闭四向滚动').onClick(() => { this.closeWheel(); })
    }
    .width(138).height(120).id('stream-wheel-pad').accessibilityText('四向滚动盘')
    .position({ x: this.wheelPadLeft(), y: this.wheelPadTop() })
    .onTouch((event: TouchEvent) => { this.handleWheelTouch(event, true); })
  }

  @Builder
  virtualMouseKey(label: string, button: number) {
    Column() {
      Text(label).fontSize(10).fontColor('#414B59').hitTestBehavior(HitTestMode.None).margin({ top: 15 })
    }.layoutWeight(1).height('100%').accessibilityText(label + '，滑动移动鼠标')
      .id(button === 1 ? 'stream-mouse-left' : 'stream-mouse-right')
      .gesture(GestureGroup(GestureMode.Exclusive,
        PanGesture({ fingers: 1, distance: 3 })
          .onActionStart(() => this.beginMouseDrag())
          .onActionUpdate((event: GestureEvent) => this.moveMousePanel(event)),
        TapGesture().onAction(() => this.remoteClick(button))
      ))
  }

  build() {
    Stack() {
        XComponent({ id: 'streamSurface', type: XComponentType.SURFACE, controller: this.xController })
          .hitTestBehavior(HitTestMode.None)
          .focusable(false)
          .width(this.surfaceWidth())
          .height(this.surfaceHeight())
          .backgroundColor(Color.Black)
          .onLoad(() => {
            const surfaceId: string = this.xController.getXComponentSurfaceId();
            this.bridge.setSurfaceId(surfaceId);
            if (!this.started && !this.exiting) {
              this.started = true;
              this.startStream();
            }
          })
        // Keep input off the native video surface. On tablets its mouse
        // compatibility mode can turn a physical wheel into a touch drag.
        Stack() {}
          .width(this.surfaceWidth()).height(this.surfaceHeight())
          .id('stream-input').hitTestBehavior(HitTestMode.Block)
          .onTouch((event: TouchEvent) => this.handleTouch(event))
          .onMouse((event: MouseEvent) => this.handleDesktopMouse(event))
          .onAxisEvent((event: AxisEvent) => this.handleDesktopScroll(event))
          .onAreaChange((oldValue: Area, newValue: Area) => {
            this.videoWidthVp = parseFloat(newValue.width.toString());
            this.videoHeightVp = parseFloat(newValue.height.toString());
          })

      if (this.statusText.length > 0) {
        Text(this.statusText)
          .hitTestBehavior(HitTestMode.None)
          .fontSize(16)
          .fontColor(Color.White)
          .backgroundColor('#80000000')
          .padding(10)
          .borderRadius(8)
      }

      if (this.connected && this.showPerf && this.statsText.length > 0) {
        Column({ space: 4 }) {
          Text(this.statsText)
            .fontSize(12)
            .fontColor(Color.White)
          Text(this.netText)
            .fontSize(12)
            .fontColor(Color.White)
          if (this.sysNetText.length > 0) {
            Text(this.sysNetText)
              .fontSize(12)
              .fontColor(Color.White)
          }
        }
        .alignItems(HorizontalAlign.Start)
        .backgroundColor('#80000000')
        .padding(8)
        .borderRadius(8)
        .accessibilityText('隐藏串流信息')
        .focusable(false)
        .onClick(() => { this.showPerf = false; })
        .position({ x: 10, y: 10 })
      } else if (this.connected && !this.showPerf) {
        Button('信息').fontSize(12).height(36)
          .fontColor(Color.White).backgroundColor('#80000000')
          .accessibilityText('显示串流信息')
          .focusable(false)
          .onClick(() => { this.showPerf = true; })
          .position({ x: 10, y: 10 })
      }

      if (this.warningText.length > 0) {
        Text(this.warningText)
          .hitTestBehavior(HitTestMode.None)
          .fontSize(16)
          .fontColor('#FFD166')
          .backgroundColor('#CC000000')
          .padding(10)
          .borderRadius(8)
      }

      if (this.connected && this.viewportWidth > 0) {
        if (this.showControls && this.mappingStep === 0) {
          Column().width('100%').height('100%').backgroundColor('#19000000')
            .position({ x: 0, y: 0 }).onClick(() => { this.closeControls(); })
          if (this.openOperation) { this.operationPanel() }
          Column() {
            this.railAction('☷', '操作', true, () => { this.operationSection = ''; this.openOperation = !this.openOperation; })
            this.railAction('⌨', '键盘', !this.viewOnly, () => {
              this.keyboardOpen = !this.keyboardOpen;
              this.openOperation = false;
            })
            this.railAction('▣', '显示桌面', !this.viewOnly, () => this.windowsShortcut(0x44))
            this.railAction('▦', '显示所有窗口', !this.viewOnly, () => this.windowsShortcut(0x09))
          }
          .width(60).height(this.viewportHeight).backgroundColor('#BF17171B')
          .position({ x: Math.max(0, this.viewportWidth - 60), y: 0 })
        } else if (this.mappingStep === 0) {
          Stack() {
            this.operationMark()
          }
            .height(46).width(46)
            .backgroundColor('#AA242124').border({ width: 1, color: '#58888787' }).borderRadius(23)
            .id('stream-tools').accessibilityText('展开串流工具')
            .focusable(false)
            .position({ x: Math.max(0, this.viewportWidth - 54), y: 18 })
            .onClick(() => {
              if (this.controlsTimer >= 0) { clearTimeout(this.controlsTimer); this.controlsTimer = -1; }
              this.showControls = true;
            })
        }
        if (!this.viewOnly && this.virtualMouseEnabled && !this.openOperation && this.mappingStep === 0) {
          if (this.mouseExpanded) {
            this.virtualMouse()
            if (this.wheelOpen) { this.wheelPad() }
            this.virtualPointer()
          } else {
            this.floatingMouse()
          }
        }
        if (!this.viewOnly && this.keyboardOpen) {
          this.streamKeyboard()
        }
        if (this.voicePhase !== VoicePhase.Idle && !(this.openOperation && this.operationSection === '语音与麦克风')) {
          Row() { this.voiceButtons() }
            .position({ x: Math.max(8, (this.viewportWidth - 270) / 2), y: this.showPerf ? 84 : 12 })
        }
        if (this.mappingStep !== 0) {
          Row({ space: 8 }) {
            Text(this.mappingStep === 1 ? '点选要映射的屏幕位置' : '按下外接键盘上的按键')
              .fontColor(Color.White).fontSize(14)
            Button('取消').onClick(() => { this.mappingStep = 0; })
          }.padding(8).borderRadius(12).backgroundColor('#E1312931')
          .position({ x: 12, y: 12 })
        }
      } else if (this.showControls) {
        Column() {
          Row() {
            Button('退出串流')
              .backgroundColor('#CC000000')
              .fontColor(Color.White)
              .onClick(() => this.exitRemote())
            Text(this.appTitle).fontSize(15).fontColor(Color.White)
              .margin({ left: 12 })
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
          }
          .width('100%')
          .padding(12)
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .position({ x: 0, y: 0 })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Color.Black)
    .alignContent(Alignment.Center)
    .onAreaChange((_: Area, area: Area) => {
      this.viewportWidth = parseFloat(area.width.toString());
      this.viewportHeight = parseFloat(area.height.toString());
    })
    .focusable(true)
    .defaultFocus(true)
    .onKeyPreIme((event: KeyEvent) => {
      if (this.keepKeysLocal()) { return false; }
      // Consume remote keystrokes before Tab navigation and Space activation.
      return this.handleDesktopKey(event);
    })
    .onKeyEvent((event: KeyEvent) => {
      if (this.keepKeysLocal()) { return false; }
      // Child focus can skip the root's pre-IME handler. Consumed keys
      // never reach this fallback.
      if (this.handleDesktopKey(event)) { return true; }
      return this.handleGamepadKey(event.keyCode, event.type === KeyType.Down);
    })
  }
}
