import { router, promptAction } from '@kit.ArkUI';
import { RouteParams } from '../common/AppTheme';
import { HostStore } from '../services/HostStore';
import { MoonApp, MoonAppList, MoonBridgeService, MoonHostInfo } from '../services/MoonBridgeService';

@Entry
@Component
struct AppListPage {
  @State hostName: string = '';
  @State hostOnline: boolean = false;
  @State checking: boolean = false;
  private hostAddress: string = '';
  private guestGeneration: number = -1;
  private expectedIdentity: string = '';
  private requestVersion: number = 0;
  private bridge: MoonBridgeService = MoonBridgeService.get();

  aboutToAppear(): void {
    this.bridge.ensureInit(getContext(this).filesDir);
    const params = router.getParams() as RouteParams;
    this.hostAddress = params?.address ?? '';
    this.guestGeneration = params?.guestGeneration ?? -1;
    this.expectedIdentity = params?.pairedIdentity ?? '';
    const saved = HostStore.load().find((host) => host.address === this.hostAddress);
    this.hostName = saved?.name ?? this.hostAddress;
    this.hostOnline = saved?.online ?? false;
    if (params?.enterDesktop === true) {
      this.enterDesktop(params.viewOnly === true, true);
    }
  }

  onPageHide(): void {
    this.requestVersion++;
    this.checking = false;
  }

  private async enterDesktop(viewOnly: boolean = false, fromDeviceList: boolean = false): Promise<void> {
    if (this.checking || this.hostAddress.length === 0) {
      return;
    }
    this.checking = true;
    const request = ++this.requestVersion;
    const tunnel = this.bridge.directGeneration;
    const guest = this.hostAddress === MoonBridgeService.DIRECT_HOST && HostStore.isGuest();
    if ((this.guestGeneration >= 0 && (!guest || tunnel !== this.guestGeneration)) ||
      (this.guestGeneration < 0 && guest)) {
      this.checking = false;
      router.back();
      return;
    }
    const current = (): boolean => request === this.requestVersion &&
      (this.hostAddress !== MoonBridgeService.DIRECT_HOST || this.bridge.directGeneration === tunnel);
    const expected = HostStore.load().find((host) => host.address === this.hostAddress)?.pairedIdentity ?? '';
    if (this.expectedIdentity && this.expectedIdentity !== expected) {
      this.checking = false;
      router.back();
      return;
    }
    try {
      const info = JSON.parse(await this.bridge.getHostInfo(this.hostAddress)) as MoonHostInfo;
      if (!current()) { return; }
      this.hostOnline = info.online;
      if (info.hostname.length > 0) {
        this.hostName = info.hostname;
      }
      if (!info.online) {
        promptAction.showToast({ message: '电脑离线，请检查网络后重试' });
        return;
      }
      if (info.pairStatus !== 1 || (expected.length > 0 && info.pairedIdentity !== expected)) {
        promptAction.showToast({ message: info.pairStatus === 0 ? '此设备的配对已失效，请返回设备列表重新配对' :
          '暂时无法验证已配对的电脑，请检查网络后重试' });
        return;
      }
      const list = JSON.parse(await this.bridge.getAppList(this.hostAddress)) as MoonAppList;
      if (!current()) { return; }
      const desktop = list.apps.find((item: MoonApp) =>
        item.title.toLowerCase() === 'desktop' || item.title === '桌面' || item.title === '进入桌面');
      if (desktop === undefined) {
        promptAction.showToast({ message: list.error ? '无法读取电脑的桌面入口' : '电脑端暂未提供桌面入口' });
        return;
      }
      if (info.runningGameId !== 0 && info.runningGameId !== desktop.id) {
        AlertDialog.show({
          title: '串流被其他应用占用',
          message: '请先结束电脑上正在运行的串流应用，再进入桌面。',
          confirm: { value: '知道了', fontColor: $r('app.color.app_primary'), action: () => {} }
        });
        return;
      }
      HostStore.rememberAddress(this.hostAddress);
      this.bridge.markStreamPaused(false);
      const route = new RouteParams();
      route.address = this.hostAddress;
      route.appId = desktop.id;
      route.appTitle = desktop.title;
      route.viewOnly = viewOnly;
      route.pairedIdentity = expected;
      route.guestGeneration = this.guestGeneration;
      if (fromDeviceList) {
        await router.replaceUrl({ url: 'pages/StreamPage', params: route });
      } else {
        await router.pushUrl({ url: 'pages/StreamPage', params: route });
      }
    } catch (error) {
      if (current()) { promptAction.showToast({ message: '进入桌面失败，请重试' }); }
    } finally {
      if (request === this.requestVersion) { this.checking = false; }
    }
  }

  build() {
    Scroll() {
      Column({ space: 19 }) {
        Row({ space: 8 }) {
          Button('‹').fontSize(29).height(38).width(32).padding(0)
            .backgroundColor(Color.Transparent).fontColor($r('app.color.app_text'))
            .accessibilityText('返回').onClick(() => { router.back(); })
          Row({ space: 4 }) {
            Circle({ width: 6, height: 6 }).fill(this.hostOnline ? '#41CC84' : '#C6BDB4')
            Text(this.hostOnline ? '在线' : '离线').fontSize(11).fontColor(Color.White)
          }
          .padding({ left: 6, right: 7, top: 4, bottom: 4 })
          .borderRadius(12).backgroundColor('#CD27201C')
          Text(this.hostName).fontSize(24).fontWeight(FontWeight.Bold)
            .fontColor($r('app.color.app_text')).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
        }
        .width('100%').height(45)

        Stack({ alignContent: Alignment.Bottom }) {
          Image($r('app.media.desktop_preview')).width('100%').height('100%')
            .objectFit(ImageFit.Cover).draggable(false)
          Row({ space: 8 }) {
            if (this.checking) {
              LoadingProgress().width(18).height(18).color(Color.White)
            }
            Text(this.checking ? '正在进入桌面…' : '进入桌面 ›')
              .fontSize(17).fontWeight(FontWeight.Medium).fontColor(Color.White)
          }
          .height(53).justifyContent(FlexAlign.Center).width('100%')
          .linearGradient({ angle: 0, colors: [['#C621170F', 0], ['#0621170F', 1]] })
        }
        .width('100%').aspectRatio(1.78).clip(true).borderRadius(13)
        .accessibilityText('进入桌面').onClick(() => { this.enterDesktop(); })
        Button('观看桌面').enabled(!this.checking).onClick(() => { this.enterDesktop(true); })
      }
      .width('100%').constraintSize({ maxWidth: 700 })
      .padding({ top: 10, bottom: 24, left: 16, right: 16 })
      .alignItems(HorizontalAlign.Center)
    }
    .width('100%').height('100%').align(Alignment.Top)
    .backgroundColor($r('app.color.app_background'))
  }
}
