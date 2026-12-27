import { router } from '@kit.ArkUI';
import { abilityAccessCtrl } from '@kit.AbilityKit';
import { VoiceBridge, VoicePhase, VoiceSession } from '../common/VoiceSession';
import { HostEntry, HostStore } from '../services/HostStore';
import { MoonBridgeService } from '../services/MoonBridgeService';
import { VoiceDevices } from './VoiceDevices';

class AudioOnlyBridge implements VoiceBridge {
  private service: MoonBridgeService = MoonBridgeService.get();
  private code: string;

  constructor(code: string) { this.code = code; }

  pairedHost(): HostEntry | undefined {
    const route = HostStore.directRoute();
    if (!route[0] || route[1] !== this.code) { return undefined; }
    return HostStore.load().find((entry: HostEntry) => entry.address === MoonBridgeService.DIRECT_HOST &&
      entry.paired && entry.pairedIdentity === route[0]);
  }

  requestVoice(mode: number): number {
    if (mode !== 1 || !this.code.startsWith('LD-F-')) { return 0; }
    return this.service.startTalkOnly(this.code, this.pairedHost()?.pairedIdentity ?? '');
  }

  voiceState(id: number): number { return this.service.voiceState(id); }
  openVoice(id: number): boolean { return this.service.openVoice(id); }
  muteVoice(id: number, muted: boolean): boolean { return this.service.muteVoice(id, muted); }
  endVoice(id: number): void { this.service.endVoice(id); }
}

@Entry
@Component
struct TalkPage {
  @State name: string = '';
  @State phase: VoicePhase = VoicePhase.Idle;
  @State notice: string = '';
  private active: boolean = false;
  private timer: number = -1;
  private call?: VoiceSession;

  aboutToAppear(): void {
    const service = MoonBridgeService.get();
    const code = service.pendingTalk;
    service.pendingTalk = '';
    if (!code.startsWith('LD-F-')) { this.notice = '请从已配对电脑或固定连接码发起。'; return; }
    const channel = new AudioOnlyBridge(code);
    this.name = channel.pairedHost()?.name ?? '远程电脑';
    this.call = new VoiceSession(channel, (phase: VoicePhase, mode: number, message: string) => {
      this.phase = phase;
      this.notice = message;
      if (phase === VoicePhase.Idle && this.timer >= 0) { clearInterval(this.timer); this.timer = -1; }
    });
  }

  onPageShow(): void { this.active = true; }
  onPageHide(): void { this.active = false; this.call?.stop(); }
  aboutToDisappear(): void { this.active = false; this.call?.stop(); }

  private eligible(): boolean {
    return this.active && AppStorage.get<boolean>('voiceForeground') === true;
  }

  private dial(): void {
    if (!this.call || this.phase !== VoicePhase.Idle || !this.eligible()) { return; }
    this.timer = setInterval(() => { this.call?.tick(this.eligible()); }, 150);
    this.call.request(1, async (): Promise<boolean> => {
      const auth = await abilityAccessCtrl.createAtManager().requestPermissionsFromUser(
        getContext(this), ['ohos.permission.MICROPHONE']);
      return auth.authResults.length === 1 && auth.authResults[0] === 0;
    }, () => this.eligible(), 65000);
  }

  private status(): string {
    if (this.phase === VoicePhase.Permission) { return '等待系统麦克风授权'; }
    if (this.phase === VoicePhase.Connecting) { return '正在连接语音…'; }
    if (this.phase === VoicePhase.Active) { return '通话中'; }
    if (this.phase === VoicePhase.Muted) { return '麦克风已静音'; }
    return this.notice || '只传输通话声音，不开启桌面或键鼠控制。';
  }

  build() {
    Column() {
      Row() {
        Button('返回').fontSize(15).fontColor($r('app.color.app_primary'))
          .backgroundColor($r('app.color.app_button_bg')).onClick(() => { this.call?.stop(); router.back(); })
        Text('仅语音').margin({ left: 16 }).fontSize(20).fontWeight(FontWeight.Medium).fontColor($r('app.color.app_text'))
      }.width('100%').padding(20)
      Scroll() {
        Column({ space: 18 }) {
          Image($r('app.media.ic_computer')).width(64).height(64).padding(16)
            .fillColor(Color.White).backgroundColor($r('app.color.app_primary')).borderRadius(22)
          Text(this.name).fontSize(25).fontWeight(FontWeight.Medium).fontColor($r('app.color.app_text'))
            .maxLines(2).textAlign(TextAlign.Center)
          Text(this.status()).fontSize(15).lineHeight(23).textAlign(TextAlign.Center).fontColor($r('app.color.app_text_dim'))
          if (this.phase === VoicePhase.Active || this.phase === VoicePhase.Muted) {
            Column() {
              VoiceDevices({ session: this.call, mode: 1, muted: this.phase === VoicePhase.Muted })
            }.width('100%').padding(12).backgroundColor('#29282B').borderRadius(18)
            Button(this.phase === VoicePhase.Muted ? '取消静音' : '静音').width('100%').height(46)
              .backgroundColor('#424146').onClick(() => { this.call?.toggleMute(); })
          }
          if (this.phase === VoicePhase.Idle) {
            Button('发起通话').enabled(this.call !== undefined).width('100%').height(48)
              .backgroundColor($r('app.color.app_primary')).onClick(() => { this.dial(); })
          } else {
            Button(this.phase === VoicePhase.Active || this.phase === VoicePhase.Muted ? '挂断' : '取消')
              .width('100%').height(48).backgroundColor('#BC3729').onClick(() => { this.call?.stop('通话已结束'); })
          }
          Text('离开此页面或切到后台会结束通话。').fontSize(12).fontColor($r('app.color.app_text_dim'))
        }.width('94%').constraintSize({ maxWidth: 460 }).padding(28)
          .backgroundColor($r('app.color.app_surface')).borderRadius(24)
      }.width('100%').layoutWeight(1)
    }.width('100%').height('100%').padding({ top: 22, bottom: 28 }).backgroundColor($r('app.color.app_background'))
  }
}
