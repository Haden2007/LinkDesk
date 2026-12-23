import { hilog } from '@kit.PerformanceAnalysisKit';
import { router, promptAction } from '@kit.ArkUI';
import { common, ConfigurationConstant } from '@kit.AbilityKit';
import { window } from '@kit.ArkUI';
import { fileIo as fs, picker } from '@kit.CoreFileKit';
import { HostEntry, HostStore } from '../services/HostStore';
import { MoonBridgeService, MoonHostInfo } from '../services/MoonBridgeService';
import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { connection, mdns } from '@kit.NetworkKit';
import { FixedPresence } from '../common/FixedPresence';
import { timeSignalOrigin } from '../services/SignalDiagnostics';
import { scanBarcode, scanCore } from '@kit.ScanKit';
import { BusinessError } from '@kit.BasicServicesKit';
import { singleInvitation } from '../common/Invitation';

interface DirectStatus {
  State: string;
  Value: string;
  Answer: string;
}

interface DirectFileStatus {
  State: string;
  Value: string;
}

function reusableInvitation(code: string): boolean {
  return code.startsWith('LD-R-') || code.startsWith('LD-F-');
}

function signaledInvitation(code: string): boolean {
  return reusableInvitation(code) || code.startsWith('LD-D-') || code.startsWith('LD-I1-');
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
  onWatch: () => void = () => {};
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
        Text('观看桌面').fontSize(16).fontColor($r('app.color.dialog_text'))
      }
      .width('100%').height(46).justifyContent(FlexAlign.Center).borderRadius(10)
      .onClick(() => {
        if (this.controller !== undefined) { this.controller.close(); }
        this.onWatch();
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
  @State nearby: HostEntry[] = [];
  @State showNearby: boolean = false;
  private nearbyTimer: number = -1;
  private firstOnlineStart: number = 0;
  private pairedOnlineMs: number = -1;
  private fixedReport: string = '';
  private fixedAttempts: number = 0;
  private testingOrigin: boolean = false;
  private lanRetryTimer: number = -1;
  @State hosts: HostEntry[] = [];
  @State browsing: boolean = false;
  @State searchingLan: boolean = false;
  @State overlayMode: string = 'none';
  @State manualAddress: string = '';
  @State scanningInvitation: boolean = false;
  @State pairPin: string = '';
  @State pairStatus: string = '';
  @State directActive: boolean = false;
  @State directAnswer: string = '';
  @State directMessage: string = '';
  @State directFamily: string = '';
  @State fileBusy: boolean = false;
  @State fileCancellable: boolean = false;
  @State fileProgress: number = 0;
  @State fileMessage: string = '';
  private fileTimer: number = -1;
  private directTimer: number = -1;
  @State directConnected: boolean = false;
  private directStartedAt: number = 0;
  @State private usingIroh: boolean = false;
  private directCode: string = '';
  private fixedPresenceCode: string = '';
  private presence: FixedPresence = new FixedPresence();
  private nextFixedProbe: number = 0;
  private fixedProbeGeneration: number = -1;
  private fixedRetryTimer: number = -1;
  private directEpoch: number = 0;
  private lastDirectPhase: string = '';
  private returningFromFixedDesktop: boolean = false;
  private directExpectedIdentity: string = '';
  private autoDirectPaused: boolean = false;
  private directConfirming: boolean = false;
  private openAfterReconnect: boolean = false;
  private watchAfterReconnect: boolean = false;
  private openingHost: boolean = false;
  private hostMenuDialog: CustomDialogController | undefined = undefined;
  private bridge: MoonBridgeService = MoonBridgeService.get();
  private lanDiscovery: mdns.DiscoveryService | undefined = undefined;
  private lanSearchTimer: number = -1;
  private hostRefreshTimer: number = -1;
  private networkWatch: connection.NetConnection | undefined = undefined;
  private networkTimer: number = -1;
  private networkKey: string = '';
  private refreshGeneration: number = 0;
  private pageVisible: boolean = false;
  private restartingDirect: boolean = false;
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
    this.bridge.resumeTunnel = (identity: string, reset: boolean): boolean => {
      if (!identity || this.fileBusy || HostStore.directRoute()[0] !== identity) { return false; }
      if (this.directActive) {
        if (reset && this.directConnected && !this.restartingDirect) {
          this.directConnected = false;
          this.restartingDirect = true;
          this.bridge.directStop();
          if (this.directTimer >= 0) { clearInterval(this.directTimer); }
          this.directTimer = setInterval(() => this.pollDirect(), 80);
        }
        return this.directConnected && this.directCode === HostStore.directRoute()[1];
      }
      this.trySavedDirect(identity, false, false, true);
      return false;
    };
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
    const cold = HostStore.load();
    for (const entry of cold) { entry.online = false; }
    HostStore.save(cold);
    this.hosts = HostStore.visible(cold);
  }

  aboutToDisappear(): void {
    this.bridge.resumeTunnel = undefined;
  }

  onPageShow(): void {
    this.pageVisible = true;
    this.hosts = HostStore.visible();
    this.firstOnlineStart = Date.now();
    this.pairedOnlineMs = -1;
    this.fixedReport = '';
    this.fixedAttempts = 0;
    this.presence.reset();
    this.nextFixedProbe = 0;
    this.showNearby = false;
    this.nearby = [];
    if (this.returningFromFixedDesktop) {
      this.returningFromFixedDesktop = false;
      const direct = HostStore.load().find((entry: HostEntry) => entry.address === MoonBridgeService.DIRECT_HOST);
      if (direct !== undefined) {
        direct.online = false;
        HostStore.upsert(direct);
        this.hosts = HostStore.visible();
      }
      this.releaseIdleFixedConnection();
    }
    this.applyBars();
    this.watchNetwork();
    this.checkNetwork();
    this.trySavedDirect();
    this.refreshHosts();
    this.searchLan();
    this.scheduleLanRetry();
    if (this.hostRefreshTimer < 0) {
      this.hostRefreshTimer = setInterval(() => {
        this.checkNetwork();
        this.trySavedDirect();
        this.refreshHosts();
        this.searchLan();
      }, 5000);
    }
  }

  onPageHide(): void {
    this.pageVisible = false;
    this.cancelLanRetry();
    this.clearNearby();
    this.refreshGeneration++;
    this.cancelFixedRetry();
    this.browsing = false;
    if (this.networkTimer >= 0) { clearTimeout(this.networkTimer); this.networkTimer = -1; }
    const watch = this.networkWatch;
    this.networkWatch = undefined;
    if (watch !== undefined) {
      try { watch.unregister(() => {}); } catch (error) {}
    }
    this.stopLanSearch();
    if (this.hostRefreshTimer >= 0) {
      clearInterval(this.hostRefreshTimer);
      this.hostRefreshTimer = -1;
    }
  }

  private watchNetwork(): void {
    if (this.networkWatch !== undefined) { return; }
    try {
      const watch = connection.createNetConnection();
      this.networkWatch = watch;
      const changed = (): void => {
        if (!this.pageVisible || this.networkWatch !== watch) { return; }
        if (this.networkTimer >= 0) { clearTimeout(this.networkTimer); }
        this.networkTimer = setTimeout(() => { this.networkTimer = -1; this.checkNetwork(); }, 250);
      };
      watch.on('netAvailable', changed);
      watch.on('netLost', changed);
      watch.on('netCapabilitiesChange', changed);
      watch.on('netConnectionPropertiesChange', changed);
      watch.register((error) => {
        if (error && this.networkWatch === watch) { this.networkWatch = undefined; }
      });
    } catch (error) { this.networkWatch = undefined; }
  }

  private probeMessage(result: number): string {
    if (result > 0) { return '邀请有效'; }
    if (result === 0) { return '暂未找到有效邀请'; }
    if (result === -2) { return '解析或建立信令连接超时'; }
    if (result === -5) { return '信令 TLS 握手超时'; }
    if (result === -6) { return '等待信令服务响应超时'; }
    if (result === -7) { return '读取信令响应超时'; }
    if (result === -3) { return '信令服务拒绝请求'; }
    if (result === -4) { return '邀请校验失败'; }
    return '信令连接失败';
  }

  private async testSignalOrigin(origin: string): Promise<void> {
    if (this.testingOrigin) { return; }
    this.testingOrigin = true;
    const generation = this.refreshGeneration;
    try {
      promptAction.showToast({ message: '正在测试信令入口…' });
      const results = await Promise.all([timeSignalOrigin(origin, false), timeSignalOrigin(origin, true)]);
      if (generation !== this.refreshGeneration || !this.pageVisible || this.overlayMode !== 'none') { return; }
      AlertDialog.show({
        title: '信令入口测速',
        message: results.join('\n\n') +
          '\n\n仅测 HTTPS 首页响应。首页返回 404 也代表已收到响应。设备在线状态和串流延迟请单独查看。',
        confirm: { value: '知道了', action: () => {} }
      });
    } finally {
      this.testingOrigin = false;
    }
  }

  private showNetworkStatus(): void {
    let summary = '暂时无法读取网络状态';
    try {
      const net = connection.getDefaultNetSync();
      if (net.netId <= 0) {
        summary = '没有默认网络，请检查 Wi-Fi 或移动数据。';
      } else {
        const props = connection.getConnectionPropertiesSync(net);
        const types = connection.getNetCapabilitiesSync(net).bearerTypes;
        const vpn = types.includes(connection.NetBearType.BEARER_VPN) || props.interfaceName.startsWith('vpn-tun');
        const name = vpn ? 'VPN' : types.includes(connection.NetBearType.BEARER_WIFI) ? 'Wi-Fi' :
          types.includes(connection.NetBearType.BEARER_CELLULAR) ? '移动数据' :
          types.includes(connection.NetBearType.BEARER_ETHERNET) ? '以太网' : '其他网络';
        const addresses = props.linkAddresses.map((item: connection.LinkAddress) => item.address.address.toLowerCase());
        const v4 = addresses.some((ip: string) => ip.includes('.') && !ip.includes(':') && !ip.startsWith('127.'));
        const v6 = addresses.some((ip: string) => ip.includes(':') && /^[23]/.test(ip));
        summary = '默认网络　' + name + '（' + props.interfaceName + '）' +
          '\nIPv4 地址　' + (v4 ? '已分配' : '未检测到') +
          '\n公网 IPv6 地址　' + (v6 ? '已分配' : '未检测到');
        if (vpn) {
          summary += '\n若连接异常，请在代理应用的分应用设置中排除 com.linkdesk.remote，再重连 VPN。';
        }
      }
    } catch (error) {}
    const devices = this.hosts.filter((host: HostEntry) => host.paired && host.online).length;
    const timing = this.pairedOnlineMs >= 0 ? this.pairedOnlineMs.toString() + ' ms' : '尚未确认';
    const saved = HostStore.saved();
    const local = saved.filter((entry: HostEntry) => entry.paired && entry.address !== MoonBridgeService.DIRECT_HOST);
    const lan = local.length === 0 ? '无已配对地址' :
      (local.some((entry: HostEntry) => entry.online) ? '已响应' : (this.browsing ? '探测中' : '未响应'));
    const fixed = this.fixedReport || (saved.some((entry: HostEntry) =>
      this.usesFixedInvitation(entry)) ? '等待查询' : '未设置');
    const tunnel = this.directConnected ? this.directFamily + ' 已连接' :
      this.directActive ? '连接中' : '未连接';
    const origin = saved.some((item: HostEntry) => this.usesFixedInvitation(item)) ?
      this.bridge.fixedOrigin(HostStore.directRoute()[1]) : '';
    const details = summary + '\n\n已配对在线设备　' + devices.toString() +
      '\n首次发现耗时　' + timing + '\n局域网　' + lan +
      '\n固定邀请　' + fixed + '\n直连会话　' + tunnel +
      '\n\n默认网络和地址仅反映本机状态，实际连通性以连接测试为准。';
    if (origin && !this.testingOrigin) {
      AlertDialog.show({
        title: '网络诊断',
        message: details,
        primaryButton: { value: '入口测速', action: () => { this.testSignalOrigin(origin); } },
        secondaryButton: { value: '知道了', action: () => {} }
      });
      return;
    }
    AlertDialog.show({
      title: '网络诊断',
      message: details,
      confirm: { value: '知道了', action: () => {} }
    });
  }

  private cancelLanRetry(): void {
    if (this.lanRetryTimer >= 0) { clearTimeout(this.lanRetryTimer); this.lanRetryTimer = -1; }
  }

  // A new Wi-Fi link can report available before the PC is reachable. Retry
  // only saved peers and leave the fixed invitation's own backoff intact.
  private scheduleLanRetry(): void {
    this.cancelLanRetry();
    const generation = this.refreshGeneration;
    this.lanRetryTimer = setTimeout(() => {
      this.lanRetryTimer = -1;
      if (!this.pageVisible || generation !== this.refreshGeneration || this.browsing ||
        this.overlayMode === 'pair' || this.networkKey === '0') { return; }
      if (HostStore.saved().some((host: HostEntry) => host.paired && !host.online &&
        host.address !== MoonBridgeService.DIRECT_HOST)) {
        this.refreshHosts(true);
      }
    }, 1200);
  }

  private checkNetwork(): void {
    let key: string;
    try {
      const net = connection.getDefaultNetSync();
      key = net.netId > 0 ? net.netId.toString() : '0';
      if (net.netId > 0) {
        const properties = connection.getConnectionPropertiesSync(net);
        key += '/' + properties.interfaceName + '/' +
          properties.linkAddresses.map((item: connection.LinkAddress) => item.address.address).sort().join(',');
      }
    } catch (error) { return; }
    if (this.networkKey === key) { return; }
    const switched = this.networkKey.length > 0;
    this.networkKey = key;
    if (!switched) { return; }
    this.bridge.resetSignalNetwork();
    this.cancelLanRetry();
    this.firstOnlineStart = Date.now();
    this.pairedOnlineMs = -1;
    this.fixedPresenceCode = '';
    this.fixedReport = '';
    this.fixedAttempts = 0;
    this.presence.reset();
    this.nextFixedProbe = 0;
    this.refreshGeneration++;
    this.cancelFixedRetry();
    this.browsing = false;
    this.stopLanSearch();
    this.clearNearby();
    const hosts = HostStore.load();
    for (const host of hosts) { host.online = false; }
    HostStore.save(hosts);
    this.hosts = HostStore.visible(hosts);
    if (this.directActive && reusableInvitation(this.directCode) && !this.fileBusy) {
      this.restartingDirect = true;
      this.directConnected = false;
      this.directEpoch++;
      this.directConfirming = false;
      this.bridge.directStop();
    }
    if (key !== '0') {
      this.searchLan();
      if (this.openAfterReconnect && this.directExpectedIdentity) {
        this.trySavedDirect(this.directExpectedIdentity, true, this.watchAfterReconnect);
      } else {
        this.trySavedDirect();
      }
      this.refreshHosts();
      this.scheduleLanRetry();
    }
  }

  private clearNearby(): void {
    if (this.nearbyTimer >= 0) { clearTimeout(this.nearbyTimer); this.nearbyTimer = -1; }
    this.nearby = [];
    this.showNearby = false;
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
        if (!this.showNearby && !HostStore.saved().some((entry: HostEntry) =>
          entry.name.toLowerCase() === service.serviceName.toLowerCase())) { return; }
        this.lanProbes.add(service.serviceName);
        this.addDiscoveredHost(context, discovery, service);
      });
      discovery.startSearchingMDNS();
      this.searchingLan = true;
      this.lanSearchTimer = setTimeout(() => this.stopLanSearch(), 3200);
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
      const info = JSON.parse(await this.bridge.getHostInfo(address, !this.showNearby)) as MoonHostInfo;
      if (this.lanDiscovery !== discovery || !info.online || info.hostname.length === 0) { return; }
      const host = HostStore.load().find((entry: HostEntry) => entry.address === address) ??
        new HostEntry(info.hostname, address, false, false);
      this.applyHostInfo(host, info);
      if (HostStore.isHidden(host)) { return; }
      if (!host.paired && !host.manual && !host.pairedIdentity) {
        if (this.showNearby && !this.nearby.some((item: HostEntry) => item.address === host.address)) {
          this.nearby = this.nearby.concat([host]);
        }
        return;
      }
      HostStore.upsert(host);
      this.publishHosts(host);
    } catch (error) {
      // An announcement can expire before its address is resolved or contacted.
    }
  }

  private cancelFixedRetry(): void {
    if (this.fixedRetryTimer >= 0) { clearTimeout(this.fixedRetryTimer); this.fixedRetryTimer = -1; }
  }

  private async refreshFixed(generation: number): Promise<void> {
    if (!this.pageVisible || this.networkKey === '0' || this.overlayMode === 'pair' || generation !== this.refreshGeneration ||
      this.fixedProbeGeneration === generation) { return; }
    const fixed = HostStore.saved().find((entry: HostEntry) => entry.address === MoonBridgeService.DIRECT_HOST);
    if (fixed === undefined) { return; }
    this.fixedProbeGeneration = generation;
    try {
      await this.refreshOne(fixed, generation);
    } finally {
      if (this.fixedProbeGeneration === generation) { this.fixedProbeGeneration = -1; }
    }
  }

  private async fixedHostOnline(host: HostEntry, generation: number): Promise<boolean> {
    const route = HostStore.directRoute();
    if (!host.paired || route.length !== 2 || route[0] !== host.pairedIdentity ||
      !route[1].startsWith('LD-F-')) { return false; }
    const code = route[1];
    if (this.fixedPresenceCode !== code) {
      this.fixedPresenceCode = code;
      this.presence.reset();
      this.nextFixedProbe = 0;
    }
    if (Date.now() >= this.nextFixedProbe) {
      let available: number = -1;
      const epoch = this.directEpoch;
      const began = Date.now();
      this.fixedAttempts++;
      if (!this.fixedReport) { this.fixedReport = '查询中'; }
      try { available = await this.bridge.probeFixedInvitation(code); } catch (error) {}
      if (generation !== this.refreshGeneration || epoch !== this.directEpoch || this.directActive ||
        HostStore.directRoute()[1] !== code) { return false; }
      const now = Date.now();
      hilog.info(0x0000, 'LinkDeskSearch', 'probe status %{public}d elapsed %{public}d ms', available, now - began);
      this.fixedReport = this.probeMessage(available) + '，' + Math.max(0, now - began).toString() +
        ' ms（第 ' + this.fixedAttempts.toString() + ' 次）';
      this.cancelFixedRetry();
      const delay = this.presence.observe(available, now);
      this.nextFixedProbe = now + delay;
      if (delay > 0) {
        this.fixedRetryTimer = setTimeout(() => {
          this.fixedRetryTimer = -1;
          if (generation !== this.refreshGeneration || this.directActive || HostStore.directRoute()[1] !== code) { return; }
          this.nextFixedProbe = 0;
          this.refreshFixed(generation);
        }, delay);
      }
    }
    return this.presence.online(Date.now());
  }

  private releaseIdleFixedConnection(): void {
    const route = HostStore.directRoute();
    if (this.fileBusy || !this.directActive || this.openAfterReconnect ||
      !this.directCode.startsWith('LD-F-') || route[1] !== this.directCode) { return; }
    this.directConnected = false;
    this.nextFixedProbe = 0;
    this.restartingDirect = true;
    this.bridge.directStop();
  }

  private publishHosts(confirmed?: HostEntry): void {
    const visible = HostStore.visible();
    if (this.firstOnlineStart > 0 && confirmed !== undefined && confirmed.paired && confirmed.online &&
      visible.some((host: HostEntry) => host.paired && host.online && host.address === confirmed.address)) {
      this.pairedOnlineMs = Math.max(0, Date.now() - this.firstOnlineStart);
      hilog.info(0x0000, 'LinkDeskSearch', 'paired online after %{public}d ms', this.pairedOnlineMs);
      this.firstOnlineStart = 0;
    }
    if (JSON.stringify(visible) !== JSON.stringify(this.hosts)) { this.hosts = visible; }
    if (this.nearby.length > 0) {
      this.nearby = this.nearby.filter((item: HostEntry) => !HostStore.isHidden(item) &&
        !visible.some((host: HostEntry) => item.address === host.address));
    }
  }

  async refreshHosts(retryOfflineLan: boolean = false): Promise<void> {
    if (!this.pageVisible || this.overlayMode === 'pair') { return; }
    const generation = this.refreshGeneration;
    if (!retryOfflineLan) { this.refreshFixed(generation); }
    if (this.browsing) { return; }
    const list: HostEntry[] = HostStore.saved();
    const recent = HostStore.lastAddress();
    list.sort((a: HostEntry, b: HostEntry) => Number(b.paired) - Number(a.paired) ||
      Number(b.address === recent) - Number(a.address === recent));
    this.browsing = true;
    try {
      // A slow LAN address must not block the invitation or the other LAN worker.
      const pending = list.filter((host: HostEntry) => host.address !== MoonBridgeService.DIRECT_HOST &&
        (!retryOfflineLan || (host.paired && !host.online)));
      const worker = async (): Promise<void> => {
        while (pending.length > 0 && generation === this.refreshGeneration && this.pageVisible) {
          const host = pending.shift();
          if (host !== undefined) { await this.refreshOne(host, generation); }
        }
      };
      const checks: Promise<void>[] = [];
      if (pending.length > 0) { checks.push(worker()); }
      if (pending.length > 0) { checks.push(worker()); }
      await Promise.all(checks);
    } finally {
      if (generation === this.refreshGeneration) { this.browsing = false; }
    }
  }

  private async refreshOne(host: HostEntry, generation: number): Promise<void> {
    if (generation !== this.refreshGeneration || !this.pageVisible) { return; }
    const before = JSON.stringify(host);
    const tunnel = host.address === MoonBridgeService.DIRECT_HOST;
    const connected = this.directConnected;
    const epoch = this.directEpoch;
    if (tunnel && !connected) {
      if (this.directActive) {
        if (host.paired && this.directExpectedIdentity.length > 0 &&
          host.pairedIdentity === this.directExpectedIdentity) { return; }
        host.online = false;
      } else {
        host.online = await this.fixedHostOnline(host, generation);
        if (this.directActive) { return; }
      }
    } else {
      try {
        const info = JSON.parse(await this.bridge.getHostInfo(host.address, host.paired)) as MoonHostInfo;
        this.applyHostInfo(host, info);
      } catch (error) { host.online = false; }
    }
    if (generation !== this.refreshGeneration || !this.pageVisible) { return; }
    if (tunnel && (epoch !== this.directEpoch || connected !== this.directConnected)) { return; }
    const current = HostStore.load().find((entry: HostEntry) => entry.address === host.address);
    if (current !== undefined && before === JSON.stringify(current) && before !== JSON.stringify(host)) {
      HostStore.upsert(host);
    }
    this.publishHosts(host);
  }

  private applyHostInfo(host: HostEntry, info: MoonHostInfo): void {
    host.online = info.online && (info.pairStatus >= 0 || !host.paired);
    if (info.online && info.pairStatus >= 0) {
      host.paired = info.pairStatus === 1;
    }
    if (info.pairedIdentity.length > 0) {
      host.pairedIdentity = info.pairedIdentity;
    }
    if (host.online && info.hostname.length > 0) {
      host.name = info.hostname;
    }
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

  async startPairing(host: HostEntry, viewOnly: boolean = false): Promise<void> {
    const directPairing: boolean = host.address === MoonBridgeService.DIRECT_HOST && this.directConnected;
    try {
      // The direct invitation already authenticates this pairing request.
      this.pairPin = directPairing ? '' : this.generatePin();
    } catch (error) {
      promptAction.showToast({ message: '无法生成配对 PIN，请重试' });
      return;
    }
    this.pairStatus = directPairing ? '正在完成安全直连配对…' : '等待 PC 端输入 PIN...';
    this.overlayMode = 'pair';
    try {
      const begin: string = await this.bridge.pairBegin(host.address);
      if (begin === 'READY') {
        this.pairStatus = '正在完成配对校验...';
        const pin = directPairing ? '0000' : this.pairPin;
        const done: string = await this.bridge.pairComplete(host.address, pin);
        if (done === 'PAIRED') {
          host.paired = true;
          const info = JSON.parse(await this.bridge.getHostInfo(host.address)) as MoonHostInfo;
          this.applyHostInfo(host, info);
          this.rememberDirectHost(host, info);
          HostStore.upsert(host);
          HostStore.rememberAddress(host.address);
          this.overlayMode = 'none';
          promptAction.showToast({ message: '配对成功' });
          this.openPairedHost(host, viewOnly);
          return;
        }
        this.pairStatus = '配对失败: ' + done;
      } else if (begin === 'ALREADY_PAIRED') {
        const info = JSON.parse(await this.bridge.getHostInfo(host.address)) as MoonHostInfo;
        this.applyHostInfo(host, info);
        this.rememberDirectHost(host, info);
        HostStore.upsert(host);
        this.overlayMode = 'none';
        this.openPairedHost(host, viewOnly);
      } else {
        this.pairStatus = '配对失败: ' + begin;
      }
    } catch (error) {
      this.pairStatus = '配对异常: ' + JSON.stringify(error);
    }
  }

  private openPairedHost(host: HostEntry, viewOnly: boolean = false): void {
    HostStore.rememberAddress(host.address);
    this.returningFromFixedDesktop = host.address === MoonBridgeService.DIRECT_HOST &&
      this.directCode.startsWith('LD-F-') && HostStore.directRoute()[1] === this.directCode;
    router.pushUrl({ url: 'pages/AppListPage', params: { address: host.address, enterDesktop: true, viewOnly: viewOnly } });
  }

  async onHostClick(host: HostEntry, viewOnly: boolean = false): Promise<void> {
    if (this.openingHost || this.overlayMode === 'pair') { return; }
    this.openingHost = true;
    try {
      const staleTunnel = host.address === MoonBridgeService.DIRECT_HOST && !this.directConnected;
      if (staleTunnel && host.online && host.paired && host.pairedIdentity &&
        HostStore.directRoute()[1]?.startsWith('LD-F-') && this.trySavedDirect(host.pairedIdentity, true, viewOnly)) {
        return;
      }
      if (host.paired && (!host.online || staleTunnel) && host.pairedIdentity) {
        const alternatives = HostStore.load().filter((entry: HostEntry) => entry.address !== host.address &&
          entry.pairedIdentity === host.pairedIdentity &&
          (entry.address !== MoonBridgeService.DIRECT_HOST || this.directConnected));
        alternatives.sort((a: HostEntry, b: HostEntry) => Number(b.online) - Number(a.online));
        for (const alternative of alternatives) {
          const info = JSON.parse(await this.bridge.getHostInfo(alternative.address)) as MoonHostInfo;
          if (info.online && info.pairStatus === 1 && info.pairedIdentity === host.pairedIdentity) {
            this.applyHostInfo(alternative, info);
            HostStore.upsert(alternative);
            this.publishHosts();
            this.openPairedHost(alternative, viewOnly);
            return;
          }
        }
      }
      if (staleTunnel) {
        if (host.paired && host.pairedIdentity && this.trySavedDirect(host.pairedIdentity, true, viewOnly)) { return; }
        this.tab = 1;
        this.directMessage = '上次的点对点会话已结束，暂未找到已配对电脑的其他可用地址。';
        return;
      }
      if (!host.online) {
        const info = JSON.parse(await this.bridge.getHostInfo(host.address)) as MoonHostInfo;
        this.applyHostInfo(host, info);
        HostStore.upsert(host);
        this.publishHosts();
        if (!host.online) {
          if (host.paired && host.pairedIdentity && this.trySavedDirect(host.pairedIdentity, true, viewOnly)) {
            return;
          }
          promptAction.showToast({ message: '电脑当前不可达，请确认被控服务和网络已连接' });
          return;
        }
      }
      if (host.paired) {
        this.openPairedHost(host, viewOnly);
      } else {
        await this.startPairing(host, viewOnly);
      }
    } catch (error) {
      promptAction.showToast({ message: '无法连接电脑，请稍后重试' });
    } finally {
      this.openingHost = false;
    }
  }

  private rememberDirectHost(host: HostEntry, info: MoonHostInfo): void {
    if (host.address === MoonBridgeService.DIRECT_HOST && reusableInvitation(this.directCode) &&
      info.pairStatus === 1 && info.pairedIdentity) {
      HostStore.saveDirect(info.pairedIdentity, this.directCode);
    }
  }

  private trySavedDirect(onlyIdentity: string = '', open: boolean = false, watch: boolean = false, resuming: boolean = false): boolean {
    if (this.scanningInvitation) { return false; }
    if (!open && this.autoDirectPaused) { return false; }
    if (!open && !resuming && this.pageVisible && this.networkKey === '0') { return false; }
    const route = HostStore.directRoute();
    if (route.length !== 2 || (onlyIdentity && route[0] !== onlyIdentity)) { return false; }
    // The device list reads the host's advertised offer. Only a desktop or file session consumes it.
    if (!open && !resuming && this.tab !== 1 && route[1].startsWith('LD-F-')) { return false; }
    const saved = HostStore.load().find((host: HostEntry) => host.address === MoonBridgeService.DIRECT_HOST &&
      host.paired && host.pairedIdentity === route[0]);
    if (saved === undefined || this.directConnected) { return false; }
    if (this.directActive) {
      if (open && this.directExpectedIdentity === route[0]) {
        this.openAfterReconnect = true;
        this.watchAfterReconnect = watch;
      }
      return this.directExpectedIdentity === route[0];
    }
    this.openAfterReconnect = open;
    this.watchAfterReconnect = watch;
    return this.startDirect(route[1], route[0]);
  }

  private startDirect(code: string, expectedIdentity: string = ''): boolean {
    if (this.directActive) {
      promptAction.showToast({ message: '请先断开当前直连' });
      return false;
    }
    const result: number = this.bridge.directStart(code);
    if (!this.pageVisible) { hilog.info(0x0000, 'LinkDeskResume', 'renew tunnel'); }
    if (result !== 0) {
      const message = result < 0 ? (code.startsWith('LD-I1-') ? '此版本未包含 iroh，请使用原生连接码' : '此安装包不支持 UDP 直连') :
        result === 2 ? '请先断开当前直连' : '邀请连接码无效或已过期';
      if (!expectedIdentity) { promptAction.showToast({ message: message }); }
      return false;
    }
    if (!expectedIdentity) {
      this.tab = 1;
      this.overlayMode = 'none';
      this.autoDirectPaused = false;
    }
    this.lastDirectPhase = '';
    this.directEpoch++;
    this.directConfirming = false;
    this.cancelFixedRetry();
    this.presence.reset();
    this.nextFixedProbe = 0;
    this.directStartedAt = Date.now();
    this.directCode = code;
    this.usingIroh = code.startsWith('LD-I1-');
    this.directExpectedIdentity = expectedIdentity;
    this.directActive = true;
    this.directConnected = false;
    this.directAnswer = '';
    this.directFamily = signaledInvitation(code) ? 'UDP' : code.startsWith('LD6P-O-') ? 'IPv6' : 'IPv4';
    this.directMessage = this.usingIroh ? '正在验证 iroh 临时邀请…' : signaledInvitation(code) ? '正在自动交换直连参数…' :
      '正在查找 ' + this.directFamily + ' 直连路径…';
    this.directTimer = setInterval(() => this.pollDirect(), 80);
    return true;
  }

  private disconnectByUser(): void {
    this.autoDirectPaused = true;
    this.directEpoch++;
    this.directConnected = false;
    this.directConfirming = false;
    this.openAfterReconnect = false;
    this.watchAfterReconnect = false;
    this.restartingDirect = this.directActive;
    this.directMessage = '已断开直连';
    this.bridge.directStop();
  }

  private async verifySavedDirect(expected: string): Promise<void> {
    const epoch = this.directEpoch;
    this.directConfirming = true;
    try {
      const info = JSON.parse(await this.bridge.getHostInfo(MoonBridgeService.DIRECT_HOST)) as MoonHostInfo;
      if (epoch !== this.directEpoch || this.restartingDirect) { return; }
      const latest = JSON.parse(this.bridge.directPoll()) as DirectStatus;
      if (!this.directActive || latest.State !== 'connected' || this.directExpectedIdentity !== expected) { return; }
      const host = HostStore.load().find((entry: HostEntry) => entry.address === MoonBridgeService.DIRECT_HOST &&
        entry.pairedIdentity === expected && entry.paired);
      if (host !== undefined && info.online && info.pairStatus === 0 && info.pairedIdentity === expected) {
        HostStore.saveDirect('', '');
        this.applyHostInfo(host, info);
        host.online = false;
        HostStore.upsert(host);
        this.publishHosts();
      }
      if (host === undefined || !info.online || info.pairStatus !== 1 || info.pairedIdentity !== expected) {
        this.bridge.directStop();
        return;
      }
      this.directConnected = true;
      if (this.directTimer >= 0) {
        clearInterval(this.directTimer);
        this.directTimer = setInterval(() => this.pollDirect(), 700);
      }
      this.applyHostInfo(host, info);
      HostStore.upsert(host);
      this.publishHosts(host);
      this.directMessage = '已恢复 ' + this.directFamily + ' 直连，耗时 ' +
        ((Date.now() - this.directStartedAt) / 1000).toFixed(1) + ' 秒';
      if (this.openAfterReconnect) { this.openPairedHost(host, this.watchAfterReconnect); }
    } catch (error) {
      if (epoch === this.directEpoch) { this.bridge.directStop(); }
    } finally {
      if (epoch === this.directEpoch) {
        this.openAfterReconnect = false;
        this.watchAfterReconnect = false;
        this.directConfirming = false;
      }
    }
  }

  private pollDirect(): void {
    const status = JSON.parse(this.bridge.directPoll()) as DirectStatus;
    if (!this.pageVisible && this.lastDirectPhase !== status.State) {
      this.lastDirectPhase = status.State;
      hilog.info(0x0000, 'LinkDeskResume', 'direct phase %{public}s', status.State);
    }
    if (this.restartingDirect && status.State !== 'closed' && status.State !== 'error') { return; }
    if (status.State === 'starting' && !this.directConnected) {
      if (status.Value === 'fetch') {
        this.directMessage = '正在读取电脑的固定邀请…';
      } else if (status.Value === 'gather') {
        this.directMessage = '正在检查本机直连地址…';
      } else if (status.Value === 'publish') {
        this.directMessage = '正在发送直连应答…';
      } else if (status.Value === 'confirm') {
        this.directMessage = '未收到回执，正在直接验证电脑身份…';
      }
    } else if (status.State === 'checking' && !this.directConnected) {
      this.directMessage = '已交换参数，正在验证直连路径…';
    } else if (status.State === 'waiting') {
      this.directAnswer = status.Answer;
      this.directMessage = '复制确认码，粘贴到电脑的直连窗口';
    } else if (status.State === 'connected' && !this.directConnected) {
      if (status.Value.startsWith('IPv4 ') || status.Value.startsWith('IPv6 ')) {
        this.directFamily = status.Value.slice(0, 4);
      }
      if (this.directExpectedIdentity) {
        this.directMessage = this.directFamily + ' 已连通，正在确认配对身份…';
        if (!this.directConfirming) { this.verifySavedDirect(this.directExpectedIdentity); }
        return;
      }
      this.directConnected = true;
      this.directAnswer = '';
      this.directMessage = (this.usingIroh ? 'iroh 实验 · ' : '原生 · ') + this.directFamily + ' 点对点连接已建立';
      this.manualAddress = MoonBridgeService.DIRECT_HOST;
      this.addManualHost(true);
      this.manualAddress = '';
    } else if (status.State === 'error' || status.State === 'closed') {
      clearInterval(this.directTimer);
      this.directTimer = -1;
      this.directEpoch++;
      this.directConfirming = false;
      this.directActive = false;
      this.directConnected = false;
      this.directAnswer = '';
      this.refreshHosts();
      if (this.restartingDirect) {
        this.restartingDirect = false;
        if (this.pageVisible && this.networkKey !== '0') {
          this.trySavedDirect(this.directExpectedIdentity, this.openAfterReconnect, this.watchAfterReconnect);
        }
        return;
      }
      if (this.usingIroh) {
        this.directCode = '';
        this.directMessage = status.State === 'error' ? 'iroh 直连失败，请生成新实验码或改用原生连接码' : 'iroh 临时连接已结束';
      } else if (status.Value === 'fixedSetupTimeout') {
        this.directMessage = '连接准备超时，请检查网络后重试，已保留配对';
      } else if (status.Value.includes('no udp6 candidates')) {
        this.directMessage = '当前网络未取得可用于直连的公网 IPv6 地址';
      } else {
        this.directMessage = status.State === 'error' ?
          this.directFamily + ' 直连失败，请检查网络或生成新邀请' : this.directFamily + ' 直连已断开';
      }
      if (this.openAfterReconnect && this.pageVisible) {
        this.openAfterReconnect = false;
        this.watchAfterReconnect = false;
        promptAction.showToast({ message: '未能连接已配对电脑，请稍后点设备重试' });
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

  private async beginFileTransfer(upload: boolean): Promise<void> {
    if (this.fileBusy || !this.directConnected) { return; }
    this.fileBusy = true;
    this.fileProgress = 0;
    this.fileMessage = upload ? '请选择要上传的文件' : '正在下载共享文件…';
    const context = this.getUIContext().getHostContext() as common.UIAbilityContext;
    const stage = context.cacheDir + '/linkdesk-file-' + Date.now().toString() + '.part';
    const invitation = this.directCode;
    let started = false;
    try {
      if (upload) {
        const options = new picker.DocumentSelectOptions();
        options.maxSelectNumber = 1;
        const selected = await new picker.DocumentViewPicker(context).select(options);
        if (selected.length === 0) {
          this.fileMessage = '';
          return;
        }
        const input = await fs.open(selected[0], fs.OpenMode.READ_ONLY);
        try {
          const info = await fs.stat(input.fd);
          if (info.size > 32 * 1024 * 1024 * 1024) {
            this.fileMessage = '文件超过 32 GB';
            return;
          }
          await fs.copyFile(input.fd, stage);
        } finally {
          await fs.close(input);
        }
      }
      if (!this.directConnected || invitation !== this.directCode || this.bridge.directFileStart(upload, stage) !== 0) {
        this.fileMessage = '直连不可用，文件未传输';
        return;
      }
      started = true;
      this.fileCancellable = true;
      this.fileMessage = upload ? '正在上传文件…' : '正在下载共享文件…';
      this.fileTimer = setInterval(() => this.pollFileTransfer(context, stage, upload), 250);
    } catch (error) {
      this.fileMessage = '无法读取所选文件或创建临时文件';
    } finally {
      if (!started) {
        await this.removeFileStage(stage);
        this.fileBusy = false;
      }
    }
  }

  private pollFileTransfer(context: common.UIAbilityContext, stage: string, upload: boolean): void {
    const status = JSON.parse(this.bridge.directFilePoll()) as DirectFileStatus;
    if (status.State === 'fileProgress') {
      this.fileProgress = Math.max(0, Math.min(100, Number(status.Value)));
    } else if (status.State === 'fileVerifying') {
      this.fileCancellable = false;
      this.fileMessage = '正在完成文件校验…';
    } else if (status.State === 'complete' || status.State === 'cancelled' || status.State === 'failed') {
      clearInterval(this.fileTimer);
      this.fileTimer = -1;
      this.fileCancellable = false;
      this.finishFileTransfer(context, stage, upload, status.State);
    }
  }

  private async finishFileTransfer(context: common.UIAbilityContext, stage: string, upload: boolean,
    status: string): Promise<void> {
    try {
      if (status === 'cancelled') {
        this.fileMessage = '文件传输已取消';
      } else if (status === 'failed') {
        this.fileMessage = '文件传输失败，请检查直连状态、电脑端共享授权和存储空间';
      } else if (upload) {
        this.fileMessage = '电脑已接收文件并通过校验';
      } else {
        this.fileMessage = '校验通过，请选择保存位置';
        const options = new picker.DocumentSaveOptions();
        options.newFileNames = ['LinkDesk-download'];
        const selected = await new picker.DocumentViewPicker(context).save(options);
        if (selected.length === 0) {
          this.fileMessage = '已取消保存';
          return;
        }
        const output = await fs.open(selected[0], fs.OpenMode.WRITE_ONLY | fs.OpenMode.TRUNC);
        try {
          await fs.copyFile(stage, output.fd);
        } finally {
          await fs.close(output);
        }
        this.fileMessage = '文件已保存';
      }
    } catch (error) {
      this.fileMessage = '无法保存文件，请检查目标位置和存储空间';
    } finally {
      await this.removeFileStage(stage);
      this.fileBusy = false;
      if (this.tab !== 1 && this.pageVisible) { this.releaseIdleFixedConnection(); }
    }
  }

  private async removeFileStage(path: string): Promise<void> {
    try {
      await fs.unlink(path);
    } catch (error) {
      // Failed downloads may not have created a completed staging file.
    }
  }

  private async scanInvitation(): Promise<void> {
    if (this.scanningInvitation || this.checkingAddress || this.openingHost) { return; }
    if (this.directActive) {
      promptAction.showToast({ message: '请先在远程协助中断开当前直连' });
      return;
    }
    this.scanningInvitation = true;
    let code: string = '';
    try {
      const context = this.getUIContext().getHostContext() as common.UIAbilityContext;
      const result = await scanBarcode.startScanForResult(context, {
        scanTypes: [scanCore.ScanType.QR_CODE], enableMultiMode: false, enableAlbum: true
      });
      code = singleInvitation(result.originalValue);
      if (!code) {
        promptAction.showToast({ message: '请扫描电脑「接收直连」中的 LinkDesk 二维码' });
        return;
      }
    } catch (error) {
      if ((error as BusinessError).code !== 1000500002) {
        promptAction.showToast({ message: '扫码未完成，可粘贴电脑上的连接码' });
      }
      return;
    } finally {
      this.scanningInvitation = false;
    }
    // The saved-device path calls trySavedDirect synchronously. Release the
    // background reconnect guard before dispatching the user's explicit scan.
    this.connectInvitation(code);
  }

  private connectInvitation(code: string): void {
    const saved = HostStore.directRoute();
    if (saved[1] === code && saved[0]) {
      const host = HostStore.load().find((entry: HostEntry) => entry.address === MoonBridgeService.DIRECT_HOST &&
        entry.paired && entry.pairedIdentity === saved[0]);
      if (host !== undefined) {
        this.overlayMode = 'none';
        this.manualAddress = '';
        this.autoDirectPaused = false;
        this.onHostClick(host);
        return;
      }
    }
    if (this.startDirect(code)) { this.manualAddress = ''; }
  }

  async addManualHost(connect: boolean = false): Promise<void> {
    if (this.checkingAddress) { return; }
    const input: string = this.manualAddress.trim();
    const code = singleInvitation(input);
    if (code) {
      this.connectInvitation(code);
      return;
    }
    if (signaledInvitation(input)) {
      promptAction.showToast({ message: '连接码不完整，请重新复制或扫码' });
      return;
    }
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
    }
    entry.manual = true;
    HostStore.upsert(entry);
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
      this.applyHostInfo(entry, info);
      this.rememberDirectHost(entry, info);
      HostStore.reveal(entry);
      HostStore.upsert(entry);
      this.publishHosts();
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
        onWatch: () => {
          this.onHostClick(host, true);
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

  private usesFixedInvitation(host: HostEntry): boolean {
    if (!host.paired || host.address !== MoonBridgeService.DIRECT_HOST) { return false; }
    const route = HostStore.directRoute();
    return route.length === 2 && route[0] === host.pairedIdentity && route[1].startsWith('LD-F-');
  }

  private async testHost(host: HostEntry): Promise<void> {
    if (!this.directConnected && this.usesFixedInvitation(host)) {
      if (this.directActive) {
        promptAction.showToast({ message: '正在建立直连' });
        return;
      }
      const generation = this.refreshGeneration;
      this.nextFixedProbe = 0;
      this.cancelFixedRetry();
      if (this.fixedProbeGeneration === generation) {
        promptAction.showToast({ message: '正在查询固定邀请，请稍后查看网络诊断' });
        return;
      }
      await this.refreshFixed(generation);
      if (generation === this.refreshGeneration && this.pageVisible && this.fixedReport) {
        promptAction.showToast({ message: '固定邀请　' + this.fixedReport });
      }
      return;
    }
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
    if (!this.directConnected && this.usesFixedInvitation(host)) {
      AlertDialog.show({
        title: '主机详情',
        message: '名称　' + host.name + '\n已配对，使用固定邀请\n' +
          (this.fixedReport || '尚未查询') + '\n直连会话　' + (this.directActive ? '连接中' : '未连接'),
        confirm: { value: '关闭', action: () => {} }
      });
      return;
    }
    if (!host.paired && !host.manual) {
      AlertDialog.show({
        title: '附近的未配对电脑',
        message: '名称：' + host.name + '\n地址：' + host.address + '\n由局域网发现，未授权远控，不会自动保存。',
        confirm: { value: '关闭', action: () => {} }
      });
      return;
    }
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
          if (host.address === MoonBridgeService.DIRECT_HOST ||
            (host.pairedIdentity && HostStore.directRoute()[0] === host.pairedIdentity)) {
            this.disconnectByUser();
          }
          if (!HostStore.load().some((item: HostEntry) => item.address === host.address)) { HostStore.upsert(host); }
          HostStore.remove(host.address);
          this.publishHosts();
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
    .accessibilityText(title).onClick(() => {
      const leavingAssistance = this.tab === 1 && index !== 1;
      this.tab = index;
      if (leavingAssistance) { this.releaseIdleFixedConnection(); }
      if (index === 1) { this.trySavedDirect(); }
    })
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
        if (this.directActive && !this.directConnected && host.pairedIdentity &&
          host.pairedIdentity === this.directExpectedIdentity) {
          Text('正在连接…').fontSize(12).fontColor($r('app.color.app_primary'))
        }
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
      Button('诊断').fontSize(12).height(30).padding({ left: 10, right: 10 })
        .fontColor($r('app.color.app_primary')).backgroundColor($r('app.color.app_button_bg'))
        .accessibilityText('网络诊断').onClick(() => this.showNetworkStatus())
      Button(this.showNearby && this.searchingLan ? '搜索中…' : '搜索附近').fontSize(12).height(30).padding({ left: 11, right: 11 })
        .fontColor($r('app.color.app_text')).backgroundColor($r('app.color.app_button_bg'))
        .onClick(() => {
          this.onlineExpanded = true;
          this.offlineExpanded = true;
          this.nextFixedProbe = 0;
          this.cancelFixedRetry();
          this.stopLanSearch();
          this.clearNearby();
          this.showNearby = true;
          this.nearbyTimer = setTimeout(() => this.clearNearby(), 15000);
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
          Row({ space: 10 }) {
            Button('扫码连接').height(41).backgroundColor($r('app.color.app_primary'))
              .enabled(!this.scanningInvitation).onClick(() => { this.scanInvitation(); })
            Button('输入连接码').height(41).fontColor($r('app.color.app_primary'))
              .backgroundColor($r('app.color.app_button_bg')).onClick(() => { this.overlayMode = 'add'; })
          }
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
    if (this.nearby.length > 0) {
      Text('附近未配对的电脑').fontSize(14).fontColor($r('app.color.app_text_dim'))
      ForEach(this.nearby, (host: HostEntry) => { this.deviceCard(host); }, (host: HostEntry) => host.address)
    }
  }

  @Builder
  addressField(placeholder: string) {
    TextInput({ text: this.manualAddress, placeholder: placeholder })
      .type(InputType.URL).enableAutoFill(false)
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
      Text('使用直连码可自动配对。通过普通电脑地址连接时，首次配对仍需在被控端确认。')
        .fontSize(13).fontColor($r('app.color.app_text_dim')).lineHeight(21)
      Row() {
        Text('伙伴的直连码').fontSize(15).fontColor($r('app.color.app_text')).layoutWeight(1)
        Button('扫码连接').fontSize(13).height(32).fontColor($r('app.color.app_primary'))
          .backgroundColor($r('app.color.app_button_bg')).margin({ right: 10 })
          .enabled(!this.scanningInvitation).onClick(() => { this.scanInvitation(); })
        Text('最近连接').fontSize(13).fontColor($r('app.color.app_primary'))
          .onClick(() => { this.overlayMode = 'recent'; })
      }
      .width('100%').margin({ top: 8 })
      this.addressField('输入原生连接码、iroh 实验码或电脑地址')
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
        Button('断开直连').onClick(() => {
          this.disconnectByUser();
        })
      }
      Divider().color($r('app.color.app_divider'))
      Text('文件传输').fontSize(17).fontWeight(FontWeight.Medium).fontColor($r('app.color.app_text'))
      if (this.usingIroh && this.directActive) {
        Text('iroh 临时连接仅支持桌面串流，传文件请使用原生连接码').fontSize(13).fontColor($r('app.color.app_text_dim'))
      } else if (!this.directConnected && !this.fileBusy) {
        Text('建立直连后可上传或下载单个文件').fontSize(13).fontColor($r('app.color.app_text_dim'))
      }
      Row({ space: 10 }) {
        Button('下载共享文件').enabled(this.directConnected && !this.usingIroh && !this.fileBusy)
          .onClick(() => { this.beginFileTransfer(false); })
        Button('上传文件').enabled(this.directConnected && !this.usingIroh && !this.fileBusy)
          .onClick(() => { this.beginFileTransfer(true); })
      }.width('100%')
      if (this.fileBusy) {
        Progress({ value: this.fileProgress, total: 100, type: ProgressType.Linear })
          .width('100%').color($r('app.color.app_primary'))
      }
      if (this.fileMessage.length > 0) {
        Text(this.fileMessage).fontSize(13).fontColor($r('app.color.app_text_dim'))
      }
      if (this.fileCancellable) {
        Button('取消传输').onClick(() => {
          this.fileCancellable = false;
          this.bridge.directFileCancel();
        })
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
          Button('扫码连接').height(42).width('100%').borderRadius(12)
            .fontColor($r('app.color.app_primary')).backgroundColor($r('app.color.app_button_bg'))
            .enabled(!this.scanningInvitation).onClick(() => { this.scanInvitation(); })
          this.addressField('输入原生连接码、iroh 实验码或电脑地址')
          Button(this.manualAddress.trim().startsWith('LD-') ? '连接并进入桌面' : '添加电脑').height(45).width('100%').borderRadius(12)
            .backgroundColor($r('app.color.app_primary')).enabled(this.manualAddress.trim().length > 0)
            .onClick(() => { this.addManualHost(); })
        } else if (this.overlayMode === 'pair') {
          if (this.pairPin.length > 0) {
            Text(this.pairPin).fontSize(46).fontWeight(FontWeight.Bold).fontColor($r('app.color.app_primary'))
            Text('请在 Windows 的 LinkDesk 被控设置里输入此 PIN')
              .fontSize(15).textAlign(TextAlign.Center).fontColor($r('app.color.app_text'))
          }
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
