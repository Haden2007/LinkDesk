import { router, window } from '@kit.ArkUI';
import { AppTheme, RouteParams } from '../common/AppTheme';
import { promptAction } from '@kit.ArkUI';
import { MoonBridgeService, MoonHostInfo, MoonLaunchResult } from '../services/MoonBridgeService';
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

class VideoSetupInfo {
  width: number = 0;
  height: number = 0;
}

class StreamStats {
  fps: number = 0;
  hostLatencyMs: number = 0;
  rttUs: number = 0;
  pendingVideoFrames: number = 0;
  framesSubmitted: number = 0;
  framesRendered: number = 0;
  lastRenderAgeMs: number = 0;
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
  @StorageLink('streamBitrate') streamBitrate: number = 10000;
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
  @State statusText: string = '准备串流...';
  @State connected: boolean = false;
  @State showControls: boolean = true;
  @State mouseExpanded: boolean = false;
  @State mouseX: number = -1;
  @State mouseY: number = -1;
  @State pointerX: number = -1;
  @State pointerY: number = -1;
  @State keyboardOpen: boolean = false;
  @State keyboardText: string = '';
  private dragX: number = 0;
  private dragY: number = 0;
  private padX: number = 0;
  private padY: number = 0;
  private wheelOffset: number = 0;
  private wheelHeld: boolean = false;
  private screenTouches: Set<number> = new Set();
  @State statsText: string = '';
  @State netText: string = '';
  @State warningText: string = '';
  private lastStatsBytes: number = 0;
  private lastRenderedFrames: number = 0;
  private lastStatsMs: number = 0;
  private lastSysBytes: number = 0;
  private lastSysMs: number = 0;
  @State sysNetText: string = '';
  private lastSysMBs: number = 0;
  private sessionBitrate: number = 0;
  private restarting: boolean = false;
  private starting: boolean = false;
  private windowSamples: number = 0;
  private windowLatencyHigh: number = 0;
  private windowLossBad: number = 0;
  private warnCooldownMs: number = 0;
  private warnCount: number = 0;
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
  private stopRequested: boolean = false;
  private leftToBackground: boolean = false;
  private retryCount: number = 0;

  aboutToAppear(): void {
    this.bridge.ensureInit(getContext(this).filesDir);
    this.videoAspect = this.streamWidth / this.streamHeight;
    if (this.bridge.isStreamPaused()) {
      // App was killed/suspended while streaming; go back to the app list
      // instead of reconnecting automatically.
      this.exiting = true;
      setTimeout(() => {
        router.back();
      }, 100);
      return;
    }
    const params = router.getParams() as RouteParams;
    if (params !== undefined && params.address !== undefined) {
      this.address = params.address;
      this.appId = params.appId ?? 0;
      this.appTitle = params.appTitle ?? '';
    }
    this.enterFullscreen();
    this.bridge.setEventCallback((type: string, payload: string) => {
      if (type === 'connected') {
        this.connected = true;
        this.showControls = false;
        this.retryCount = 0;
        this.statusText = '';
        this.startStatsPolling();
      } else if (type === 'terminated') {
        this.connected = false;
        this.stopStatsPolling();
        if (this.starting || this.restarting) {
          return;
        }
        if (!this.exiting && this.retryCount < 2) {
          this.retryCount = this.retryCount + 1;
          this.statusText = '连接中断，正在重连（' + this.retryCount.toString() + '/2）...';
          const delay: number = 3000 + this.retryCount * 2000;
          setTimeout(() => {
            if (!this.exiting) {
              this.startStream();
            }
          }, delay);
        } else if (!this.exiting) {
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
    this.scheduleHideControls();
  }

  onPageHide(): void {
    this.cancelScreenTouches();
    // Android behavior: leaving the app ends the stream. Never navigate while
    // in background (doing so can block the UI thread and freeze the app).
    this.bridge.markStreamPaused(true);
    if (!this.exiting) {
      this.exiting = true;
      this.leftToBackground = true;
      this.requestStop();
      this.exitFullscreen();
    }
  }

  onPageShow(): void {
    if (this.exiting && this.bridge.isStreamPaused() && !this.leftToBackground) {
      setTimeout(() => {
        router.back();
      }, 80);
      return;
    }
    if (this.leftToBackground) {
      this.leftToBackground = false;
      this.exiting = true;
      this.requestStop();
      setTimeout(() => {
        router.back();
      }, 120);
    }
  }

  requestStop(): void {
    if (!this.stopRequested) {
      this.stopRequested = true;
      this.bridge.stopConnection();
      this.bridge.clearEventCallback();
    }
  }

  onBackPress(): boolean {
    if (this.exiting) {
      return false;
    }
    if (this.immersiveMode) {
      if (this.escOnSwipe && this.connected) {
        this.bridge.sendKeyboard(0x1B, 0x03, 0, 0);
        setTimeout(() => {
          this.bridge.sendKeyboard(0x1B, 0x04, 0, 0);
        }, 40);
      }
      return true;
    }
    this.exiting = true;
    this.exitFullscreen();
    this.requestStop();
    setTimeout(() => {
      router.back();
    }, 180);
    return true;
  }

  aboutToDisappear(): void {
    this.cancelScreenTouches();
    this.releaseWheel();
    this.heldKeys.forEach((key: number) => this.bridge.sendKeyboard(0x8000 | key, 0x04, 0, 0));
    this.heldKeys.clear();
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
    }).catch(() => {
    });
  }

  startStatsPolling(): void {
    if (this.statsTimer >= 0) {
      return;
    }
    this.statsTimer = setInterval(() => {
      const raw: string = this.bridge.getStats();
      try {
        const stats = JSON.parse(raw) as StreamStats;
        const nowMs: number = Date.now();
        let netMBs: number = 0;
        let renderedFps: number = 0;
        if (this.lastStatsMs > 0 && nowMs > this.lastStatsMs &&
            stats.bytesSubmitted >= this.lastStatsBytes) {
          netMBs = (stats.bytesSubmitted - this.lastStatsBytes) / 1048576.0 /
            ((nowMs - this.lastStatsMs) / 1000.0);
        }
        if (this.lastStatsMs > 0 && nowMs > this.lastStatsMs && stats.framesRendered >= this.lastRenderedFrames) {
          renderedFps = (stats.framesRendered - this.lastRenderedFrames) * 1000 / (nowMs - this.lastStatsMs);
        }
        this.lastRenderedFrames = stats.framesRendered;
        this.lastStatsBytes = stats.bytesSubmitted;
        this.lastStatsMs = nowMs;
        this.netText = 'VIDEO ' + netMBs.toFixed(1) + ' MB/s (成帧)';
        const totalRx: number = this.bridge.getStreamRxBytes();
        if (this.lastSysMs > 0 && nowMs > this.lastSysMs && totalRx >= this.lastSysBytes) {
          const mbps: number = (totalRx - this.lastSysBytes) / 1048576.0 /
            ((nowMs - this.lastSysMs) / 1000.0);
          this.sysNetText = 'NET ' + mbps.toFixed(1) + ' MB/s (网络)';
          this.lastSysMBs = mbps;
        }
        this.lastSysBytes = totalRx;
        this.lastSysMs = nowMs;
        const direct = this.address === MoonBridgeService.DIRECT_HOST;
        const rttMs = direct ? this.bridge.directRttMs() : stats.rttUs / 1000;
        const latency = rttMs >= 0 ? rttMs.toFixed(1) + 'ms' : '—';
        this.statsText = 'FPS ' + renderedFps.toFixed(1) +
          (direct ? '  P2P RTT ' : '  RTT ') + latency +
          '  HOST ' + stats.hostLatencyMs.toFixed(1) + 'ms' +
          '  queue ' + stats.pendingVideoFrames.toString() +
          '  末帧 ' + (stats.framesRendered > 0 ? stats.lastRenderAgeMs.toString() + 'ms' : '—');
        if (renderedFps < 10 && netMBs > 2.0) {
          this.warningText = '检测到严重丢包：带宽不足，请降低码率/分辨率';
        } else if (renderedFps > 30) {
          this.warningText = '';
        }
        this.evaluateAdaptiveBitrate(stats, netMBs, renderedFps);
      } catch (e) {
        this.statsText = '';
      }
    }, 1000);
  }

  stopStatsPolling(): void {
    if (this.statsTimer >= 0) {
      clearInterval(this.statsTimer);
      this.statsTimer = -1;
    }
  }

  scheduleHideControls(): void {
    if (this.controlsTimer >= 0) {
      clearTimeout(this.controlsTimer);
    }
    this.controlsTimer = setTimeout(() => {
      this.showControls = false;
    }, 4000);
  }

  toggleControls(): void {
    this.showControls = !this.showControls;
    if (this.showControls) {
      this.scheduleHideControls();
    }
  }

  async startStream(): Promise<void> {
    if (this.connected || this.exiting || this.starting) {
      return;
    }
    this.starting = true;
    try {
      const infoText: string = await this.bridge.getHostInfo(this.address);
      const info = JSON.parse(infoText) as MoonHostInfo;
      const direct = this.address === MoonBridgeService.DIRECT_HOST;
      if (this.sessionBitrate === 0) {
        this.sessionBitrate = direct ? Math.min(this.streamBitrate, 6500) : this.streamBitrate;
      }
      const effectiveBitrate: number = this.sessionBitrate;
      this.windowSamples = 0;
      this.windowLatencyHigh = 0;
      this.windowLossBad = 0;
      this.bridge.setVideoRange(this.fullRange, this.stretchVideo);
      const riParts: string[] = this.bridge.generateRiKey().split(':');
      const riKeyHex: string = riParts[0];
      const riKeyId: number = Number.parseInt(riParts[1]);
      const titleLower: string = this.appTitle.toLowerCase();
      const wantVirtualDisplay: boolean = this.useVirtualDisplay ||
        titleLower.indexOf('virtual display') >= 0 || this.appTitle.indexOf('虚拟') >= 0;
      const launchText: string = await this.bridge.launchApp(this.address, this.appId,
        this.streamWidth, this.streamHeight, this.streamFps, effectiveBitrate, riKeyHex, riKeyId,
        wantVirtualDisplay, this.audioConfig, this.enableSops, this.hostAudio,
        this.appId > 0 && info.runningGameId === this.appId);
      const launch = JSON.parse(launchText) as MoonLaunchResult;
      if (!launch.ok) {
        const message: string = launch.error === 'gamesession0'
          ? '主机上已有应用在运行' : ('启动应用失败: ' + launch.error);
        promptAction.showToast({ message: message });
        this.statusText = message;
        setTimeout(() => {
          this.exiting = true;
          this.exitFullscreen();
          router.back();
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
      const ret: number = await this.bridge.startConnection(this.address, info.appVersion, '',
        launch.sessionUrl, info.serverCodecModeSupport, this.streamWidth, this.streamHeight,
        this.streamFps, effectiveBitrate, direct ? 944 : 1024, 0, this.audioConfig, supportedFormats, 0, riKeyHex,
        ivHex, 0, 1,
        this.fullRange ? 1 : 0);
      if (ret !== 0 && !this.connected) {
        const message: string = '连接失败: ' + ret.toString();
        this.statusText = message;
        promptAction.showToast({ message: message });
        setTimeout(() => {
          this.exiting = true;
          this.exitFullscreen();
          router.back();
        }, 1500);
      } else if (ret === 0) {
        this.statusText = '';
      }
    } catch (error) {
      this.statusText = '串流异常: ' + JSON.stringify(error);
    } finally {
      this.starting = false;
    }
  }

  private cancelScreenTouches(): void {
    if (this.screenTouches.size > 0) {
      this.bridge.sendScreenTouch(7, 0, 0, 0);
      this.screenTouches.clear();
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
    if (this.connected && this.nativeTouchMode && this.forwardScreenTouch(event)) {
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
    if (event.touches.length >= 3) {
      if (event.type === TouchType.Down) {
        this.toggleControls();
      }
      this.singleFingerDown = false;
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
      this.singleFingerDown = false;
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
    } else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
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
      } else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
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
    } else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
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
    if (!this.connected || !this.gamepadEnabled) {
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

  evaluateAdaptiveBitrate(stats: StreamStats, videoMBs: number, renderedFps: number): void {
    if (!this.adaptiveBitrate || this.lastSysMs === 0) {
      return;
    }
    const now: number = Date.now();
    const sysMBs: number = this.lastSysMBs;
    const lossRatio: number = sysMBs > 0.3 ? (1.0 - videoMBs / sysMBs) : 0;
    const lossy: boolean = (sysMBs > 1.0 && lossRatio > 0.75) ||
      (sysMBs > 1.5 && renderedFps < 5);
    if (lossy) {
      this.windowLossBad++;
    }
    if (stats.hostLatencyMs > 100) {
      this.windowLatencyHigh++;
    }
    this.windowSamples++;
    if (this.windowSamples < 5) {
      return;
    }
    const latencyBad: boolean = this.windowLatencyHigh * 5 >= this.windowSamples * 4;
    const lossBad: boolean = this.windowLossBad * 5 >= this.windowSamples * 4;
    this.windowSamples = 0;
    this.windowLatencyHigh = 0;
    this.windowLossBad = 0;
    if ((!lossBad && !latencyBad) || now < this.warnCooldownMs || this.warnCount >= 2) {
      return;
    }
    if (this.warnCount === 0) {
      this.warnCount = 1;
      this.warnCooldownMs = now + 20000;
      promptAction.showToast({ message: '码率过高，推荐降低码率，否则会非常卡顿', duration: 4500 });
    } else if (this.warnCount === 1 && now - (this.warnCooldownMs - 20000) >= 20000) {
      this.warnCount = 2;
      promptAction.showToast({
        message: '码率过高，推荐降低码率，否则会非常卡顿\n　　　（可在设置中关闭此提醒）',
        duration: 10000
      });
    }
  }

  private handleDesktopKey(event: KeyEvent): boolean {
    const key = desktopKey(event.keyCode);
    if (!this.connected || key === 0) {
      return false;
    }
    const down = event.type === KeyType.Down;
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

  private handleDesktopMouse(event: MouseEvent): void {
    if (!this.connected || this.videoWidthVp < 1 || this.videoHeightVp < 1) {
      return;
    }
    const x = Math.min(this.videoWidthVp - 1, Math.max(0, event.x));
    const y = Math.min(this.videoHeightVp - 1, Math.max(0, event.y));
    this.bridge.sendMousePosition(x, y, this.videoWidthVp, this.videoHeightVp);
    const button = event.button === MouseButton.Left ? 1 : event.button === MouseButton.Middle ? 2 :
      event.button === MouseButton.Right ? 3 : event.button === MouseButton.Back ? 4 :
      event.button === MouseButton.Forward ? 5 : 0;
    if (button !== 0 && (event.action === MouseAction.Press || event.action === MouseAction.Release)) {
      this.bridge.sendMouseButton(event.action === MouseAction.Press ? 0x07 : 0x08, button);
    }
  }

  private handleDesktopScroll(event: AxisEvent): void {
    const scroll = Math.round(event.getVerticalAxisValue());
    if (this.connected && scroll !== 0) {
      this.bridge.sendMouseScroll(-scroll);
    }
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

  private targetX(): number {
    const left = (this.viewportWidth - this.videoWidthVp) / 2;
    const x = this.pointerX < 0 ? this.largeMouseLeft() - 18 : this.pointerX;
    return Math.max(left, Math.min(x, left + this.videoWidthVp - 1));
  }

  private targetY(): number {
    const top = (this.viewportHeight - this.videoHeightVp) / 2;
    const y = this.pointerY < 0 ? this.largeMouseTop() + 7 : this.pointerY;
    return Math.max(top, Math.min(y, top + this.videoHeightVp - 1));
  }

  private sendPointerPosition(): void {
    const left = (this.viewportWidth - this.videoWidthVp) / 2;
    const top = (this.viewportHeight - this.videoHeightVp) / 2;
    this.bridge.sendMousePosition(this.targetX() - left, this.targetY() - top, this.videoWidthVp, this.videoHeightVp);
  }

  private beginPointerDrag(): void {
    this.padX = this.targetX();
    this.padY = this.targetY();
  }

  private movePointer(event: GestureEvent, scale: number): void {
    this.pointerX = Math.max(0, this.padX + event.offsetX * scale);
    this.pointerY = Math.max(0, this.padY + event.offsetY * scale);
    this.sendPointerPosition();
  }

  private moveMousePanel(event: GestureEvent): void {
    const rail = this.showControls ? 93 : 0;
    this.mouseX = this.overlayPosition(this.dragX + event.offsetX, this.viewportWidth - rail, 138);
    this.mouseY = this.overlayPosition(this.dragY + event.offsetY, this.viewportHeight, 126);
    this.pointerX = -1;
    this.pointerY = -1;
    this.sendPointerPosition();
  }

  private remoteClick(button: number): void {
    this.sendPointerPosition();
    this.bridge.sendMouseButton(0x07, button);
    this.bridge.sendMouseButton(0x08, button);
  }

  private releaseWheel(): void {
    if (this.wheelHeld) {
      this.bridge.sendMouseButton(0x08, 2);
      this.wheelHeld = false;
    }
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
    this.exiting = true;
    this.requestStop();
    this.exitFullscreen();
    setTimeout(() => { router.back(); }, 180);
  }

  @Builder
  streamTool(label: string, action: () => void) {
    Button(label).height(40).fontSize(13).fontColor('#FFF5EC')
      .backgroundColor('#80572F1D').borderRadius(10).onClick(action)
  }

  @Builder
  floatingMouse() {
    Stack({ alignContent: Alignment.Top }) {
      Column().width(19).height(25).borderRadius(8).backgroundColor('#FFFFFF').margin({ top: 10 })
      Column().width(2).height(5).borderRadius(1).backgroundColor('#171717').margin({ top: 14 })
    }
      .width(46).height(46).backgroundColor('#DC101010').borderRadius(23)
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
          this.pointerX = -1;
          this.pointerY = -1;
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
    .width(38).height(38).accessibilityText('远程点击位置，可拖动').accessibilityLevel('yes')
    .position({ x: this.targetX() - 15, y: this.targetY() - 10 })
    .gesture(GestureGroup(GestureMode.Exclusive,
      PanGesture({ fingers: 1, distance: 3 })
        .onActionStart(() => this.beginPointerDrag())
        .onActionUpdate((event: GestureEvent) => this.movePointer(event, 1)),
      TapGesture().onAction(() => this.remoteClick(1))
    ))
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
          .accessibilityText('拖动虚拟鼠标')
          .position({ x: 0, y: 71 })
          .gesture(PanGesture({ fingers: 1, distance: 3 })
            .onActionStart(() => { this.dragX = this.largeMouseLeft(); this.dragY = this.largeMouseTop(); })
            .onActionUpdate((event: GestureEvent) => this.moveMousePanel(event)))
        Column({ space: 0 }) {
          this.mouseWheelButton('▴', '上滚', 120)
          this.mouseWheelButton('▾', '下滚', -120)
        }
        .width(29).height(37).borderRadius(8).backgroundColor('#E9EFF6')
        .border({ width: 2, color: '#94979B' }).position({ x: 39, y: 10 })
        .gesture(PanGesture({ fingers: 1, distance: 4, direction: PanDirection.Vertical })
          .onActionStart(() => { this.wheelOffset = 0; })
          .onActionUpdate((event: GestureEvent) => {
            const steps = Math.trunc((event.offsetY - this.wheelOffset) / 10);
            if (steps !== 0) {
              this.wheelOffset += steps * 10;
              this.scrollWheel(-120 * steps);
            }
          }))
        Button('═').fontSize(18).fontColor('#68717B').padding(0)
          .width(29).height(29).borderRadius(8).backgroundColor('#E9EFF6')
          .border({ width: 2, color: '#94979B' }).position({ x: 39, y: 55 })
          .accessibilityText('按下滚轮，中键')
          .onTouch((event: TouchEvent) => {
            if (event.type === TouchType.Down && !this.wheelHeld) {
              this.sendPointerPosition();
              this.bridge.sendMouseButton(0x07, 2);
              this.wheelHeld = true;
            } else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
              this.releaseWheel();
            }
          })
          .onClick((event: ClickEvent) => {
            if (event.source !== SourceType.TouchScreen) { this.remoteClick(2); }
          })
      }
      .width(109).height(121).borderRadius({ topLeft: 40, topRight: 40, bottomLeft: 28, bottomRight: 28 })
      .backgroundColor('#DEE9FB').border({ width: 2, color: '#B2B8C2' }).clip(true)
      Button('×').width(29).height(29).fontSize(21).fontColor(Color.White).backgroundColor('#C63D3D3D')
        .padding(0).position({ x: 109, y: 0 }).accessibilityText('收起鼠标')
        .onClick(() => { this.releaseWheel(); this.mouseExpanded = false; })
    }
    .width(138).height(126).hitTestBehavior(HitTestMode.Transparent)
    .position({ x: this.largeMouseLeft(), y: this.largeMouseTop() })
  }

  @Builder
  mouseWheelButton(icon: string, label: string, amount: number) {
    Text(icon).fontSize(13).width('100%').layoutWeight(1).textAlign(TextAlign.Center)
      .fontColor('#7F858B').accessibilityText(label).onClick(() => this.scrollWheel(amount))
  }

  @Builder
  virtualMouseKey(label: string, button: number) {
    Column().layoutWeight(1).height('100%').accessibilityText(label + '，滑动移动指针')
      .gesture(GestureGroup(GestureMode.Exclusive,
        PanGesture({ fingers: 1, distance: 3 })
          .onActionStart(() => this.beginPointerDrag())
          .onActionUpdate((event: GestureEvent) => this.movePointer(event, 2)),
        TapGesture().onAction(() => this.remoteClick(button))
      ))
  }

  build() {
    Stack() {
        XComponent({ id: 'streamSurface', type: XComponentType.SURFACE, controller: this.xController })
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
          .onTouch((event: TouchEvent) => {
            this.handleTouch(event);
          })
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
        .onClick(() => { this.showPerf = false; })
        .position({ x: 10, y: 10 })
      } else if (this.connected && !this.showPerf) {
        Button('信息').fontSize(12).height(36)
          .fontColor(Color.White).backgroundColor('#80000000')
          .accessibilityText('显示串流信息')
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
        if (this.showControls) {
          Column({ space: 7 }) {
            this.streamTool('收起工具', () => { this.showControls = false; })
            this.streamTool('键盘', () => { this.keyboardOpen = !this.keyboardOpen; })
            this.streamTool(this.nativeTouchMode ? '切回鼠标' : '跟手触屏', () => {
              this.cancelScreenTouches();
              this.nativeTouchMode = !this.nativeTouchMode;
              this.showControls = false;
            })
            this.streamTool('显示桌面', () => this.windowsShortcut(0x44))
            this.streamTool('所有窗口', () => this.windowsShortcut(0x09))
            this.streamTool('退出串流', () => this.exitRemote())
          }
          .padding(7).width(92).backgroundColor('#E52A201B').borderRadius(13)
          .position({ x: Math.max(0, this.viewportWidth - 100), y: 8 })
        } else {
          Button('工具').height(44).width(54).fontSize(13).fontColor('#FFF5EC')
            .backgroundColor('#DE55311D').border({ width: 1, color: '#FF8B48' })
            .accessibilityText('展开串流工具')
            .position({ x: Math.max(0, this.viewportWidth - 62), y: 8 })
            .onClick(() => {
              if (this.controlsTimer >= 0) { clearTimeout(this.controlsTimer); this.controlsTimer = -1; }
              this.showControls = true;
            })
        }
        if (this.mouseExpanded) {
          this.virtualMouse()
          this.virtualPointer()
        } else {
          this.floatingMouse()
        }
        if (this.keyboardOpen) {
          Row({ space: 6 }) {
            TextInput({ text: this.keyboardText, placeholder: '输入并发送到电脑' })
              .layoutWeight(1).maxLength(1024)
              .onChange((value: string) => { this.keyboardText = value; })
              .onKeyEvent((event: KeyEvent) => { event.stopPropagation(); })
            Button('发送').onClick(() => {
              if (this.keyboardText.length > 0) {
                this.bridge.sendUtf8Text(this.keyboardText);
                this.keyboardText = '';
              }
            })
            Button('关闭').onClick(() => { this.keyboardOpen = false; })
          }
          .width(Math.min(this.viewportWidth - 16, 370)).padding(8)
          .backgroundColor('#EE2A201B').borderRadius(13)
          .position({ x: 8, y: Math.max(56, this.viewportHeight / 2 - 70) })
        }
      } else if (this.showControls) {
        Column() {
          Row() {
            Button('退出串流')
              .backgroundColor('#CC000000')
              .fontColor(Color.White)
              .onClick(() => {
                this.exiting = true;
                this.requestStop();
                this.exitFullscreen();
                setTimeout(() => {
                  router.back();
                }, 180);
              })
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
    .onKeyEvent((event: KeyEvent) => {
      if (this.handleDesktopKey(event)) {
        return true;
      }
      this.handleGamepadKey(event.keyCode, event.type === KeyType.Down);
      return false;
    })
  }
}
