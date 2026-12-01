import { router, promptAction } from '@kit.ArkUI';
import { common, ConfigurationConstant } from '@kit.AbilityKit';
import { window } from '@kit.ArkUI';
import { fileIo as fs } from '@kit.CoreFileKit';
import { HostEntry, HostStore } from '../services/HostStore';
import { MoonBridgeService, MoonHostInfo } from '../services/MoonBridgeService';
import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { mdns } from '@kit.NetworkKit';

interface DirectStatus {
  State: string;
  Value: string;
  Answer: string;
}

function validIpv6(address: string): boolean {
  const halves = address.split('::');
  if (halves.length > 2) {
    return false;
  }
  let groups = 0;
  for (const half of halves) {
    if (half.length === 0) {
      continue;
    }
    for (const group of half.split(':')) {
      if (!/^[0-9a-f]{1,4}$/i.test(group)) {
        return false;
      }
      groups++;
    }
  }
  return halves.length === 2 ? groups < 8 : groups === 8;
}

@CustomDialog
struct HostMenuDialog {
  controller?: CustomDialogController;
  hostTitle: string = '';
  onOpen: () => void = () => {};
  onTest: () => void = () => {};
  onDelete: () => void = () => {};
  onDetails: () => void = () => {};

  build() {
    Column({ space: 2 }) {
      Text(this.hostTitle)
        .fontSize(17)
        .fontColor($r('app.color.dialog_text'))
        .fontWeight(FontWeight.Medium)
        .margin({ bottom: 10 })
      Row() {
        Text('打开应用列表').fontSize(16).fontColor($r('app.color.dialog_text'))
      }
      .width('100%').height(46).justifyContent(FlexAlign.Center).borderRadius(10)
      .onClick(() => {
        if (this.controller !== undefined) { this.controller.close(); }
        this.onOpen();
      })
      Row() {
        Text('测试网络连接').fontSize(16).fontColor($r('app.color.dialog_text'))
      }
      .width('100%').height(46).justifyContent(FlexAlign.Center).borderRadius(10)
      .onClick(() => {
        if (this.controller !== undefined) { this.controller.close(); }
        this.onTest();
      })
      Row() {
        Text('查看详情').fontSize(16).fontColor($r('app.color.dialog_text'))
      }
      .width('100%').height(46).justifyContent(FlexAlign.Center).borderRadius(10)
      .onClick(() => {
        if (this.controller !== undefined) { this.controller.close(); }
        this.onDetails();
      })
      Row() {
        Text('删除电脑').fontSize(16).fontColor('#FF6B6B')
      }
      .width('100%').height(46).justifyContent(FlexAlign.Center).borderRadius(10)
      .onClick(() => {
        if (this.controller !== undefined) { this.controller.close(); }
        this.onDelete();
      })
      Button('取消')
        .width('100%').height(44).backgroundColor($r('app.color.dialog_btn'))
        .fontColor($r('app.color.dialog_text'))
        .margin({ top: 8 })
        .onClick(() => {
          if (this.controller !== undefined) { this.controller.close(); }
        })
    }
    .padding(16)
    .width(360)
    .backgroundColor($r('app.color.dialog_bg'))
    .borderRadius(16)
  }
}

@Entry
@Component
struct Index {
  @StorageLink('lightTheme') lightTheme: boolean = true;
  @State tab: number = 0;
  @State onlineExpanded: boolean = true;
  @State offlineExpanded: boolean = true;
  @State checkingAddress: boolean = false;
  @State hosts: HostEntry[] = [];
  @State browsing: boolean = false;
  @State searchingLan: boolean = false;
  @State overlayMode: string = 'none';
  @State manualAddress: string = '';
  @State pairPin: string = '';
  @State pairStatus: string = '';
  @State directActive: boolean = false;
  @State directAnswer: string = '';
  @State directMessage: string = '';
  @State directFamily: string = '';
  private directTimer: number = -1;
  private directConnected: boolean = false;
  private openingHost: boolean = false;
  private hostMenuDialog: CustomDialogController | undefined = undefined;
  private bridge: MoonBridgeService = MoonBridgeService.get();
  private lanDiscovery: mdns.DiscoveryService | undefined = undefined;
  private lanSearchTimer: number = -1;
  private hostRefreshTimer: number = -1;
  private lanProbes: Set<string> = new Set();

  @StorageLink('devMode') devMode: boolean = false;
  @StorageLink('diagLogging') diagLogging: boolean = false;

  private applyBars(): void {
    const light: boolean = this.lightTheme;
    const bg: string = light ? '#FFF5EC' : '#36393F';
    const fg: string = light ? '#000000' : '#FFFFFF';
    window.getLastWindow(getContext(this)).then((win: window.Window) => {
      win.setWindowBackgroundColor(bg);
      win.setWindowSystemBarProperties({
        statusBarColor: bg,
        navigationBarColor: bg,
        statusBarContentColor: fg,
        navigationBarContentColor: fg
      }).catch(() => {});
    }).catch(() => {});
  }

  aboutToAppear(): void {
    const context = getContext(this);
    this.bridge.ensureInit(context.filesDir);
    try {
      (getContext(this) as common.UIAbilityContext).getApplicationContext().setColorMode(this.lightTheme
        ? ConfigurationConstant.ColorMode.COLOR_MODE_LIGHT
        : ConfigurationConstant.ColorMode.COLOR_MODE_DARK);
    } catch (error) {
    }
    try {
      const f = fs.openSync(context.filesDir + '/theme_light', fs.OpenMode.CREATE | fs.OpenMode.WRITE_ONLY);
      const b = new ArrayBuffer(1);
      new Uint8Array(b)[0] = this.lightTheme ? 1 : 0;
      fs.writeSync(f.fd, b);
      fs.closeSync(f);
    } catch (error) {
    }
    this.applyBars();
    this.bridge.setDiagEnabled(this.diagLogging && this.devMode);
    this.bridge.setEventCallback((type: string, payload: string) => {
      if (type === 'terminated') {
        this.refreshHosts();
      }
    });
    this.hosts = HostStore.visible(HostStore.load().map((entry: HostEntry) => {
      entry.online = false;
      return entry;
    }));
    this.refreshHosts();
  }

  onPageShow(): void {
    this.applyBars();
    this.refreshHosts();
    this.searchLan();
    if (this.hostRefreshTimer < 0) {
      this.hostRefreshTimer = setInterval(() => this.refreshHosts(), 15000);
    }
  }

  onPageHide(): void {
    this.stopLanSearch();
    if (this.hostRefreshTimer >= 0) {
      clearInterval(this.hostRefreshTimer);
      this.hostRefreshTimer = -1;
    }
  }

  private stopLanSearch(): void {
    if (this.lanSearchTimer >= 0) {
      clearTimeout(this.lanSearchTimer);
      this.lanSearchTimer = -1;
    }
    const discovery = this.lanDiscovery;
    this.lanDiscovery = undefined;
    this.searchingLan = false;
    if (discovery !== undefined) {
      try {
        discovery.off('serviceFound');
        discovery.stopSearchingMDNS();
      } catch (error) {
        // The system may already have stopped discovery after a network change.
      }
    }
  }

  private searchLan(): void {
    if (this.lanDiscovery !== undefined) { return; }
    const context = getContext(this) as common.UIAbilityContext;
    this.lanProbes.clear();
    try {
      const discovery = mdns.createDiscoveryService(context, '_nvstream._tcp');
      this.lanDiscovery = discovery;
      discovery.on('serviceFound', (service: mdns.LocalServiceInfo) => {
        if (this.lanDiscovery !== discovery || this.lanProbes.size >= 12 ||
          this.lanProbes.has(service.serviceName)) { return; }
        this.lanProbes.add(service.serviceName);
        this.addDiscoveredHost(context, discovery, service);
      });
      discovery.startSearchingMDNS();
      this.searchingLan = true;
      this.lanSearchTimer = setTimeout(() => this.stopLanSearch(), 10000);
    } catch (error) {
      this.stopLanSearch();
    }
  }

  private async addDiscoveredHost(context: common.UIAbilityContext, discovery: mdns.DiscoveryService,
    service: mdns.LocalServiceInfo): Promise<void> {
    try {
      const resolved = await mdns.resolveLocalService(context, service);
      if (this.lanDiscovery !== discovery || resolved.port !== 47989) { return; }
      const address = resolved.host?.address.toLowerCase() ?? '';
      if ((!validIpv6(address) && !/^\d{1,3}(\.\d{1,3}){3}$/.test(address)) ||
        address.startsWith('127.') || address === '0.0.0.0' || address === '::' || address === '::1') { return; }
      const info = JSON.parse(await this.bridge.getHostInfo(address)) as MoonHostInfo;
      if (this.lanDiscovery !== discovery || !info.online || info.hostname.length === 0) { return; }
      const host = new HostEntry(info.hostname, address, info.pairStatus === 1, true);
      host.pairedIdentity = info.pairedIdentity;
      if (HostStore.isHidden(host)) { return; }
      HostStore.upsert(host);
      this.hosts = HostStore.visible();
    } catch (error) {
      // An announcement can expire before its address is resolved or contacted.
    }
  }

  async refreshHosts(): Promise<void> {
    if (this.browsing || this.overlayMode === 'pair') { return; }
    const list: HostEntry[] = HostStore.load();
    this.browsing = true;
    const updated: HostEntry[] = [];
    for (let i = 0; i < list.length; i++) {
      const host: HostEntry = list[i];
      try {
        const text: string = await this.bridge.getHostInfo(host.address);
        const info = JSON.parse(text) as MoonHostInfo;
        host.online = info.online;
        host.pairedIdentity = info.pairedIdentity;
        if (info.hostname.length > 0) {
          host.name = info.hostname;
        }
        if (info.online) {
          host.paired = info.pairStatus === 1;
        }
      } catch (error) {
        host.online = false;
      }
      updated.push(host);
    }
    const current = HostStore.load();
    const merged = current.map((host: HostEntry) =>
      updated.find((entry: HostEntry) => entry.address === host.address) ?? host);
    HostStore.save(merged);
    this.hosts = HostStore.visible(merged);
    this.browsing = false;
  }

  generatePin(): string {
    const random = cryptoFramework.createRandom();
    while (true) {
      const bytes = random.generateRandomSync(2).data;
      const number = bytes[0] * 256 + bytes[1];
      if (number < 60000) {
        return (number % 10000).toString().padStart(4, '0');
      }
    }
  }

  async startPairing(host: HostEntry): Promise<void> {
    try {
      this.pairPin = this.generatePin();
    } catch (error) {
      promptAction.showToast({ message: '无法生成配对 PIN，请重试' });
      return;
    }
    this.pairStatus = '等待 PC 端输入 PIN...';
    this.overlayMode = 'pair';
    try {
      const begin: string = await this.bridge.pairBegin(host.address);
      if (begin === 'READY') {
        this.pairStatus = '正在完成配对校验...';
        const done: string = await this.bridge.pairComplete(host.address, this.pairPin);
        if (done === 'PAIRED') {
          host.paired = true;
          HostStore.upsert(host);
          HostStore.rememberAddress(host.address);
          this.overlayMode = 'none';
          promptAction.showToast({ message: '配对成功' });
          this.openPairedHost(host);
          return;
        }
        this.pairStatus = '配对失败: ' + done;
      } else if (begin === 'ALREADY_PAIRED') {
        host.paired = true;
        HostStore.upsert(host);
        this.overlayMode = 'none';
        this.openPairedHost(host);
      } else {
        this.pairStatus = '配对失败: ' + begin;
      }
    } catch (error) {
      this.pairStatus = '配对异常: ' + JSON.stringify(error);
    }
  }

  private openPairedHost(host: HostEntry): void {
    HostStore.rememberAddress(host.address);
    router.pushUrl({ url: 'pages/AppListPage', params: { address: host.address, enterDesktop: true } });
  }

  async onHostClick(host: HostEntry): Promise<void> {
    if (this.openingHost || this.overlayMode === 'pair') { return; }
    if (host.address === MoonBridgeService.DIRECT_HOST && !this.directConnected) {
      this.tab = 1;
      this.directMessage = '上次的点对点会话已结束。请用电脑新生成的邀请码重连。';
      return;
    }
    this.openingHost = true;
    try {
      if (!host.online) {
        const info = JSON.parse(await this.bridge.getHostInfo(host.address)) as MoonHostInfo;
        if (!info.online) {
          promptAction.showToast({ message: '电脑当前不可达，请确认被控服务和网络已连接' });
          return;
        }
        host.online = true;
        host.paired = info.pairStatus === 1;
        host.pairedIdentity = info.pairedIdentity;
        HostStore.upsert(host);
        this.hosts = HostStore.visible();
      }
      if (host.paired) {
        this.openPairedHost(host);
      } else {
        await this.startPairing(host);
      }
    } catch (error) {
      promptAction.showToast({ message: '无法连接电脑，请稍后重试' });
    } finally {
      this.openingHost = false;
    }
  }

  private startDirect(code: string): void {
    const result: number = this.bridge.directStart(code);
    if (result !== 0) {
      const message = result < 0 ? '此安装包不支持 UDP 直连' :
        result === 2 ? '请先断开当前直连' : '邀请连接码无效或已过期';
      promptAction.showToast({ message: message });
      return;
    }
    this.tab = 1;
    this.overlayMode = 'none';
    this.directActive = true;
    this.directConnected = false;
    this.directAnswer = '';
    this.directFamily = code.startsWith('LD6P-O-') ? 'IPv6' : 'IPv4';
    this.directMessage = '正在查找 ' + this.directFamily + ' 直连路径…';
    this.directTimer = setInterval(() => this.pollDirect(), 350);
  }

  private pollDirect(): void {
    const status = JSON.parse(this.bridge.directPoll()) as DirectStatus;
    if (status.State === 'waiting') {
      this.directAnswer = status.Answer;
      this.directMessage = '复制确认码，粘贴到电脑的直连窗口';
    } else if (status.State === 'connected' && !this.directConnected) {
      this.directConnected = true;
      this.directAnswer = '';
      this.directMessage = this.directFamily + ' 点对点连接已建立';
      this.manualAddress = MoonBridgeService.DIRECT_HOST;
      this.addManualHost(true);
      this.manualAddress = '';
    } else if (status.State === 'error' || status.State === 'closed') {
      clearInterval(this.directTimer);
      this.directTimer = -1;
      this.directActive = false;
      this.directConnected = false;
      this.directAnswer = '';
      if (status.Value.includes('no udp6 candidates')) {
        this.directMessage = '当前网络未取得可用于直连的公网 IPv6 地址';
      } else {
        this.directMessage = status.State === 'error' ?
          this.directFamily + ' 直连失败，请检查网络或生成新邀请' : this.directFamily + ' 直连已断开';
      }
    }
  }

  private async copyDirectAnswer(): Promise<void> {
    try {
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, this.directAnswer);
      await pasteboard.getSystemPasteboard().setData(data);
      promptAction.showToast({ message: '已复制确认码' });
    } catch (error) {
      promptAction.showToast({ message: '复制失败，可以长按确认码选择复制' });
    }
  }

  async addManualHost(connect: boolean = false): Promise<void> {
    if (this.checkingAddress) { return; }
    const input: string = this.manualAddress.trim();
    if (input.startsWith('LD4-O-') || input.startsWith('LD6P-O-')) {
      this.startDirect(input);
      return;
    }
    let address: string = input.startsWith('LD6:') ? input.slice(4).trim() : input;
    if (address.startsWith('[') && address.endsWith(']')) {
      address = address.slice(1, -1);
    }
    const isDirectCode: boolean = input.startsWith('LD6:');
    const ipv6 = address.includes(':');
    if ((ipv6 && !validIpv6(address)) || (!ipv6 && !/^[a-zA-Z0-9.-]{1,253}$/.test(address)) ||
      (isDirectCode && !/^[23][0-9a-f]{3}:/i.test(address))) {
      promptAction.showToast({ message: '请输入电脑地址、IPv4 邀请码或 IPv6 直连码' });
      return;
    }
    address = address.toLowerCase();
    let entry = HostStore.load().find((host: HostEntry) => host.address === address);
    if (entry === undefined) {
      entry = new HostEntry(address, address, false, false);
      HostStore.upsert(entry);
    }
    HostStore.reveal(entry);
    this.overlayMode = 'none';
    if (!connect) {
      this.tab = 0;
      this.manualAddress = '';
      this.refreshHosts();
      return;
    }
    this.checkingAddress = true;
    try {
      const info = JSON.parse(await this.bridge.getHostInfo(address)) as MoonHostInfo;
      entry.online = info.online;
      entry.paired = info.pairStatus === 1;
      entry.pairedIdentity = info.pairedIdentity;
      entry.name = info.hostname.length > 0 ? info.hostname : entry.name;
      HostStore.reveal(entry);
      HostStore.upsert(entry);
      this.hosts = HostStore.visible();
      this.onHostClick(entry);
    } catch (error) {
      promptAction.showToast({ message: '无法连接电脑，请检查地址与网络' });
    } finally {
      this.checkingAddress = false;
    }
  }

  pageTransition() {
    PageTransitionEnter({ duration: 0, curve: Curve.Linear })
    PageTransitionExit({ duration: 0, curve: Curve.Linear })
  }

  private openHostMenu(host: HostEntry): void {
    this.hostMenuDialog = new CustomDialogController({
      builder: HostMenuDialog({
        hostTitle: host.name,
        onOpen: () => {
          this.onHostClick(host);
        },
        onTest: () => {
          this.testHost(host);
        },
        onDelete: () => {
          this.confirmDeleteHost(host);
        },
        onDetails: () => {
          this.showHostDetails(host);
        }
      }),
      autoCancel: true,
      customStyle: true,
      alignment: DialogAlignment.Center
    });
    this.hostMenuDialog.open();
  }

  private async testHost(host: HostEntry): Promise<void> {
    promptAction.showToast({ message: '正在测试连接...' });
    const start: number = Date.now();
    try {
      const text: string = await this.bridge.getHostInfo(host.address);
      const info = JSON.parse(text) as MoonHostInfo;
      const ms: number = Date.now() - start;
      promptAction.showToast({
        message: info.online ? ('连接正常，耗时 ' + ms.toString() + ' ms')
          : ('主机离线，耗时 ' + ms.toString() + ' ms')
      });
    } catch (error) {
      promptAction.showToast({ message: '连接失败：' + JSON.stringify(error) });
    }
  }

  private async showHostDetails(host: HostEntry): Promise<void> {
    try {
      const text: string = await this.bridge.getHostInfo(host.address);
      const info = JSON.parse(text) as MoonHostInfo;
      AlertDialog.show({
        title: '主机详情',
        message: '名称：' + (info.hostname.length > 0 ? info.hostname : host.name) +
          '\n地址：' + host.address +
          '\n状态：' + (info.online ? '在线' : '离线') +
          '\n配对：' + (host.paired ? '已配对' : '未配对') +
          '\n服务端版本：' + (info.appVersion.length > 0 ? info.appVersion : '未知'),
        confirm: { value: '关闭', action: () => {} }
      });
    } catch (error) {
      AlertDialog.show({
        title: '主机详情',
        message: '名称：' + host.name + '\n地址：' + host.address +
          '\n状态：' + (host.online ? '在线' : '离线') +
          '\n配对：' + (host.paired ? '已配对' : '未配对'),
        confirm: { value: '关闭', action: () => {} }
      });
    }
  }

  private confirmDeleteHost(host: HostEntry): void {
    AlertDialog.show({
      title: '删除电脑',
      message: '确定要删除 ' + host.name + '（' + host.address + '）吗？',
      primaryButton: {
        value: '删除',
        action: () => {
          HostStore.remove(host.address);
          this.hosts = HostStore.visible();
          this.refreshHosts();
          promptAction.showToast({ message: '已删除' });
        }
      },
      secondaryButton: {
        value: '取消',
        action: () => {}
      }
    });
  }

  @Builder
  navigation(title: string, icon: Resource, index: number) {
    Column({ space: 4 }) {
      Image(icon).width(24).height(24)
        .fillColor(this.tab === index ? $r('app.color.app_primary') : $r('app.color.app_text_dim'))
      Text(title).fontSize(11)
        .fontColor(this.tab === index ? $r('app.color.app_primary') : $r('app.color.app_text_dim'))
    }
    .justifyContent(FlexAlign.Center).layoutWeight(1).height(62)
    .accessibilityText(title).onClick(() => { this.tab = index; })
  }

  @Builder
  deviceCard(host: HostEntry) {
    Row() {
      Stack({ alignContent: Alignment.TopStart }) {
        Image($r('app.media.desktop_preview')).width('100%').height('100%')
          .objectFit(ImageFit.Cover).opacity(host.online ? 1 : 0.53).draggable(false)
        if (host.online) {
          Row({ space: 4 }) {
            Circle({ width: 6, height: 6 }).fill('#41CC84')
            Text('在线').fontSize(10).fontColor(Color.White)
          }
          .padding({ left: 5, right: 6, top: 2, bottom: 2 })
          .backgroundColor('#B527201C').borderRadius(12).margin({ left: 5, top: 5 })
        }
      }
      .width('35%').height('100%')
      Column({ space: 6 }) {
        Text(host.name).fontSize(16).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          .fontColor(host.online ? $r('app.color.app_text') : $r('app.color.app_text_dim'))
        Image(host.paired ? $r('app.media.ic_computer') : $r('app.media.ic_lock'))
          .width(19).height(19).padding(3).fillColor(Color.White)
          .backgroundColor($r('app.color.app_primary')).borderRadius(4)
          .opacity(host.online ? 1 : 0.6)
      }
      .alignItems(HorizontalAlign.Start).layoutWeight(1).padding({ left: 14, right: 9 })
      Text('›').fontSize(25).fontColor($r('app.color.app_text_dim')).margin({ right: 13 })
    }
    .height(78).width('100%').backgroundColor($r('app.color.app_surface'))
    .borderRadius(12).clip(true)
    .accessibilityText(host.name + (host.online ? '，在线' : '，离线'))
    .onClick(() => { this.onHostClick(host); })
    .gesture(LongPressGesture({ repeat: false, duration: 500 }).onAction(() => { this.openHostMenu(host); }))
  }

  @Builder
  deviceSection(online: boolean) {
    Column({ space: 9 }) {
      Row({ space: 8 }) {
        Text((online ? '在线设备 ' : '离线设备 ') +
          this.hosts.filter((host: HostEntry) => host.online === online).length.toString())
          .fontSize(14).fontColor($r('app.color.app_text_dim'))
        Text((online ? this.onlineExpanded : this.offlineExpanded) ? '⌃' : '⌄')
          .fontSize(15).fontColor($r('app.color.app_text_dim'))
      }
      .width('100%').height(28)
      .onClick(() => {
        if (online) { this.onlineExpanded = !this.onlineExpanded; }
        else { this.offlineExpanded = !this.offlineExpanded; }
      })
      if (online ? this.onlineExpanded : this.offlineExpanded) {
        ForEach(this.hosts.filter((host: HostEntry) => host.online === online),
          (host: HostEntry) => { this.deviceCard(host); }, (host: HostEntry) => host.address)
      }
    }
    .width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder
  devices() {
    Row({ space: 9 }) {
      Text('可控设备').fontSize(25).fontWeight(FontWeight.Bold)
        .fontColor($r('app.color.app_text')).layoutWeight(1)
      Button(this.searchingLan ? '搜索中…' : '搜索设备').fontSize(12).height(30).padding({ left: 11, right: 11 })
        .fontColor($r('app.color.app_text')).backgroundColor($r('app.color.app_button_bg'))
        .onClick(() => {
          this.onlineExpanded = true;
          this.offlineExpanded = true;
          this.refreshHosts();
          this.searchLan();
        })
      Button('+').fontSize(22).height(32).width(32).padding(0)
        .fontColor($r('app.color.app_primary')).backgroundColor($r('app.color.app_button_bg'))
        .accessibilityText('添加电脑').onClick(() => { this.overlayMode = 'add'; })
    }
    .width('100%').height(49)
    if (this.hosts.length === 0) {
      Column({ space: 15 }) {
        if (this.browsing) {
          LoadingProgress().width(30).height(30).color($r('app.color.app_primary'))
        } else {
          Image($r('app.media.ic_computer')).width(43).height(43).fillColor($r('app.color.app_primary'))
          Text('还没有可控设备').fontSize(17).fontColor($r('app.color.app_text'))
          Button('添加电脑').height(41).backgroundColor($r('app.color.app_primary'))
            .onClick(() => { this.overlayMode = 'add'; })
        }
      }
      .width('100%').height(235).justifyContent(FlexAlign.Center)
    } else {
      if (this.hosts.some((host: HostEntry) => host.online)) {
        this.deviceSection(true)
      }
      if (this.hosts.some((host: HostEntry) => !host.online)) {
        this.deviceSection(false)
      }
    }
  }

  @Builder
  addressField(placeholder: string) {
    TextInput({ text: this.manualAddress, placeholder: placeholder })
      .height(46).width('100%').borderRadius(11).fontSize(15)
      .maxLength(12000)
      .backgroundColor($r('app.color.app_background'))
      .onChange((value: string) => { this.manualAddress = value; })
  }

  @Builder
  assistance() {
    Text('远程协助').fontSize(25).fontWeight(FontWeight.Bold)
      .fontColor($r('app.color.app_text')).height(49)
    Column({ space: 13 }) {
      Text('远控伙伴设备').fontSize(19).fontWeight(FontWeight.Medium).fontColor($r('app.color.app_text'))
      Text('输入伙伴电脑的直连码或地址，首次连接需要在电脑端完成 PIN 配对。')
        .fontSize(13).fontColor($r('app.color.app_text_dim')).lineHeight(21)
      Row() {
        Text('伙伴的直连码').fontSize(15).fontColor($r('app.color.app_text')).layoutWeight(1)
        Text('最近连接').fontSize(13).fontColor($r('app.color.app_primary'))
          .onClick(() => { this.overlayMode = 'recent'; })
      }
      .width('100%').margin({ top: 8 })
      this.addressField('输入直连邀请码或电脑地址')
      Button(this.checkingAddress ? '正在连接…' : '开始远控')
        .height(47).width('100%').borderRadius(12).margin({ top: 13 })
        .backgroundColor($r('app.color.app_primary'))
        .enabled(this.manualAddress.trim().length > 0 && !this.checkingAddress)
        .onClick(() => { this.addManualHost(true); })
      if (this.directMessage.length > 0) {
        Text(this.directMessage).fontSize(14).fontColor($r('app.color.app_text_dim'))
      }
      if (this.directAnswer.length > 0) {
        Text(this.directAnswer).fontSize(13).maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis }).copyOption(CopyOptions.LocalDevice)
        Button('复制确认码').onClick(() => { this.copyDirectAnswer(); })
      }
      if (this.directActive) {
        Button('断开直连').onClick(() => { this.bridge.directStop(); })
      }
    }
    .width('100%').alignItems(HorizontalAlign.Start).padding(20)
    .borderRadius(14).backgroundColor($r('app.color.app_surface'))
  }

  @Builder
  preference(title: string, icon: Resource, page: string) {
    Row({ space: 14 }) {
      Image(icon).width(22).height(22).fillColor($r('app.color.app_primary'))
      Text(title).fontSize(16).fontColor($r('app.color.app_text')).layoutWeight(1)
      Text('›').fontSize(22).fontColor($r('app.color.app_text_dim'))
    }
    .padding({ left: 16, right: 16 }).width('100%').height(54)
    .onClick(() => { router.pushUrl({ url: page }); })
  }

  @Builder
  profile() {
    Text('我的').fontSize(25).fontWeight(FontWeight.Bold).fontColor($r('app.color.app_text')).height(49)
    Row({ space: 13 }) {
      Image($r('app.media.profile_avatar')).width(46).height(46).borderRadius(12)
      Text('LinkDesk 远程').fontSize(19).fontWeight(FontWeight.Medium).fontColor($r('app.color.app_text'))
    }
    .width('100%').height(80).padding({ left: 16 })
    .borderRadius(14).backgroundColor($r('app.color.app_surface'))
    Column() {
      this.preference('设置', $r('app.media.ic_settings'), 'pages/SettingsPage')
      Divider().color($r('app.color.app_divider')).margin({ left: 16, right: 16 })
      this.preference('新手教程', $r('app.media.ic_help'), 'pages/HelpPage')
    }
    .width('100%').borderRadius(14).clip(true).backgroundColor($r('app.color.app_surface'))
  }

  @Builder
  sheet() {
    Column() {
      Blank().width('100%').layoutWeight(1)
        .onClick(() => { if (this.overlayMode !== 'pair') { this.overlayMode = 'none'; } })
      Column({ space: 14 }) {
        Row() {
          Blank().width(32)
          Text(this.overlayMode === 'add' ? '连接电脑' : this.overlayMode === 'pair' ? '配对电脑' : '最近连接')
            .layoutWeight(1).textAlign(TextAlign.Center).fontSize(18).fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.app_text'))
          Button('×').width(32).height(32).fontSize(23).padding(0)
            .fontColor($r('app.color.app_text_dim')).backgroundColor($r('app.color.app_button_bg'))
            .accessibilityText('关闭').onClick(() => { this.overlayMode = 'none'; })
        }
        .width('100%')
        if (this.overlayMode === 'add') {
          this.addressField('输入直连邀请码或电脑地址')
          Button('添加电脑').height(45).width('100%').borderRadius(12)
            .backgroundColor($r('app.color.app_primary')).enabled(this.manualAddress.trim().length > 0)
            .onClick(() => { this.addManualHost(); })
        } else if (this.overlayMode === 'pair') {
          Text(this.pairPin).fontSize(46).fontWeight(FontWeight.Bold).fontColor($r('app.color.app_primary'))
          Text('请在 Windows 的 LinkDesk 被控设置里输入此 PIN')
            .fontSize(15).textAlign(TextAlign.Center).fontColor($r('app.color.app_text'))
          Text(this.pairStatus).fontSize(13).fontColor($r('app.color.app_text_dim'))
        } else {
          if (this.recentHosts().length === 0) {
            Text('暂无连接记录').fontSize(15).fontColor($r('app.color.app_text_dim')).padding(14)
          } else {
            Scroll() {
              Column() {
                ForEach(this.recentHosts(), (host: HostEntry) => {
                  Column({ space: 3 }) {
                    Text(host.name).fontSize(16).fontColor($r('app.color.app_text'))
                    Text(host.address).fontSize(12).fontColor($r('app.color.app_text_dim'))
                  }
                  .width('100%').padding({ top: 10, bottom: 10 }).alignItems(HorizontalAlign.Start)
                  .onClick(() => { this.manualAddress = host.address; this.overlayMode = 'none'; })
                  Divider().color($r('app.color.app_divider'))
                }, (host: HostEntry) => host.address)
              }
              .width('100%')
            }
            .width('100%').constraintSize({ maxHeight: 230 })
          }
        }
      }
      .width('100%').constraintSize({ maxWidth: 560 }).padding(19)
      .backgroundColor($r('app.color.app_surface')).borderRadius({ topLeft: 20, topRight: 20 })
    }
    .width('100%').height('100%').backgroundColor('#66000000')
  }

  private recentHosts(): HostEntry[] {
    const result: HostEntry[] = [];
    for (const address of HostStore.recentAddresses()) {
      const host = this.hosts.find((entry: HostEntry) => entry.address === address);
      if (host !== undefined) {
        result.push(host);
      }
    }
    return result;
  }

  build() {
    Stack() {
      Column() {
        Scroll() {
          Column({ space: 14 }) {
            if (this.tab === 0) { this.devices() }
            else if (this.tab === 1) { this.assistance() }
            else { this.profile() }
          }
          .width('100%').constraintSize({ maxWidth: 700 })
          .alignItems(HorizontalAlign.Start).padding({ left: 16, right: 16, top: 10, bottom: 24 })
        }
        .width('100%').layoutWeight(1).align(Alignment.Top)
        Divider().color($r('app.color.app_divider'))
        Row() {
          this.navigation('我的设备', $r('app.media.ic_computer'), 0)
          this.navigation('远程协助', $r('app.media.ic_assist'), 1)
          this.navigation('我的', $r('app.media.ic_profile'), 2)
        }
        .width('100%').backgroundColor($r('app.color.app_surface'))
      }
      .width('100%').height('100%')
      if (this.overlayMode !== 'none') { this.sheet() }
    }
    .width('100%').height('100%').backgroundColor($r('app.color.app_background'))
  }
}
