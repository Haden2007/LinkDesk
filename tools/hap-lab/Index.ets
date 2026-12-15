import { connection, socket } from '@kit.NetworkKit';
import { BusinessError } from '@kit.BasicServicesKit';

const LOCAL = '127.0.0.1';

// No address field. Only a port from the system settings and this device's own addresses.
class LocalInterface {
  name: string;
  ip: string;
  constructor(name: string, ip: string) {
    this.name = name;
    this.ip = ip;
  }
}

async function localAddresses(): Promise<LocalInterface[]> {
  const addresses: LocalInterface[] = [];
  try {
    for (const net of await connection.getAllNets()) {
      const caps = await connection.getNetCapabilities(net);
      const wifi = caps.bearerTypes.includes(connection.NetBearType.BEARER_WIFI);
      if (!wifi && !caps.bearerTypes.includes(connection.NetBearType.BEARER_ETHERNET)) { continue; }
      const props = await connection.getConnectionProperties(net);
      for (const link of props.linkAddresses) {
        const host = link.address.address;
        if (/^\d+\.\d+\.\d+\.\d+$/.test(host) && host !== '0.0.0.0' &&
          !addresses.some((item: LocalInterface) => item.ip === host)) {
          addresses.push(new LocalInterface(wifi ? 'Wi-Fi' : 'Ethernet', host));
        }
      }
    }
  } catch (err) {
    throw new Error('network ' + (err as BusinessError).code);
  }
  return addresses;
}

class LocalCheck {
  private stopped: boolean = false;
  private listener?: socket.TCPSocketServer;
  private client?: socket.TCPSocket;
  private peer?: socket.TCPSocketConnection;

  async stop(): Promise<void> {
    this.stopped = true;
    const client = this.client;
    this.client = undefined;
    if (client) { await client.close().catch(() => {}); }
    await this.closeControl();
  }

  private async closeControl(): Promise<void> {
    const listener = this.listener;
    this.listener = undefined;
    const peer = this.peer;
    this.peer = undefined;
    if (peer) { await peer.close().catch(() => {}); }
    if (listener) { await listener.close().catch(() => {}); }
  }

  private async tryPort(address: string, port: number): Promise<string> {
    if (this.stopped) { return 'cancelled'; }
    const sock = socket.constructTCPSocketInstance();
    this.client = sock;
    const start = Date.now();
    let received: number = 0;
    sock.on('message', (info: socket.SocketMessageInfo) => {
      received += info.message.byteLength;
    });
    try {
      // A local bind also prevents silently choosing a different source interface.
      await sock.bind({ address: address, port: 0, family: 1 });
      if (this.stopped) { return 'cancelled'; }
      await sock.connect({ address: { address: address, port: port, family: 1 }, timeout: 1500 });
      const duration = Date.now() - start;
      // Never send a command, token or authentication reply to the selected service.
      await new Promise<void>((resolve) => { setTimeout(resolve, 500); });
      return 'TCP OK (' + duration + ' ms), RX ' + received + ' B';
    } catch (err) {
      return 'TCP error ' + (err as BusinessError).code + ' (' + (Date.now() - start) + ' ms)';
    } finally {
      if (this.client === sock) {
        this.client = undefined;
        await sock.close().catch(() => {});
      }
    }
  }

  async run(port: number, compareWifi: boolean): Promise<string> {
    const results: string[] = [];
    const server = socket.constructTCPSocketServerInstance();
    this.listener = server;
    server.on('connect', (peer: socket.TCPSocketConnection) => {
      if (this.stopped || this.listener !== server || this.peer) {
        peer.close().catch(() => {});
        return;
      }
      this.peer = peer;
      peer.send({ data: 'TEST' }).catch(() => {});
    });
    try {
      await server.listen({ address: LOCAL, port: 0, family: 1 });
      const control = await server.getLocalAddress();
      if (control.address !== LOCAL || !control.port) { return '未取得回环端口'; }
      const positive = await this.tryPort(LOCAL, control.port);
      results.push('对照  ' + positive);
      await this.closeControl();
      if (this.stopped || !positive.includes('RX 4 B')) { return results.join('\n'); }
      results.push('关闭后  ' + await this.tryPort(LOCAL, control.port));
      if (port === 0 || this.stopped) { return results.join('\n'); }
      results.push('本机回环  ' + await this.tryPort(LOCAL, port));
      if (this.stopped || !compareWifi) { return results.join('\n'); }
      const local = await localAddresses();
      if (!local.some((item: LocalInterface) => item.name === 'Wi-Fi')) { results.push('无本机 Wi-Fi IPv4'); }
      for (const item of local) {
        if (this.stopped) { break; }
        results.push('本机 ' + item.name + '  ' + await this.tryPort(item.ip, port));
      }
    } catch (err) {
      results.push('系统错误 ' + ((err as BusinessError).code ?? (err as Error).message));
    } finally {
      await this.stop();
    }
    return results.join('\n');
  }
}

@Entry
@Component
struct Index {
  @State port: string = '';
  @State result: string = '';
  @State busy: boolean = false;
  @State compareWifi: boolean = false;
  private task?: LocalCheck;

  onPageHide(): void { this.cancel(); }
  aboutToDisappear(): void { this.cancel(); }

  private cancel(): void {
    const current = this.task;
    this.task = undefined;
    if (current) {
      current.stop().catch(() => {});
      this.result = '已停止';
    }
    this.busy = false;
  }

  private async check(): Promise<void> {
    if (this.busy) { return; }
    const port = Number(this.port);
    if (this.port !== '' && (!/^\d{4,5}$/.test(this.port) || port < 1024 || port > 65535)) {
      this.result = '请填写 1024 至 65535 之间的端口';
      return;
    }
    const current = new LocalCheck();
    this.task = current;
    this.busy = true;
    this.result = '检查中…';
    const deadline = setTimeout(() => { if (this.task === current) { this.cancel(); } }, 7000);
    try {
      const result = await current.run(port, this.compareWifi);
      if (this.task === current) { this.result = result; }
    } catch {
      if (this.task === current) { this.result = '系统未能创建测试连接'; }
      await current.stop();
    } finally {
      clearTimeout(deadline);
      if (this.task === current) {
        this.task = undefined;
        this.busy = false;
      }
    }
  }

  build() {
    Scroll() {
      Column({ space: 16 }) {
        Text('LinkDesk · 本机连接验证').fontSize(23).fontWeight(FontWeight.Bold)
        Text('仅在自己的设备上测试。输入系统“无线调试”显示的端口，留空时仅运行回环自检。')
        TextInput({ placeholder: '无线调试端口（可留空）', text: this.port })
          .type(InputType.Number).maxLength(5).enabled(!this.busy)
          .onChange((value: string) => { this.port = value; this.result = ''; })
        Row({ space: 10 }) {
          Text('同时对照本机 Wi-Fi 地址').fontSize(15).layoutWeight(1)
          Toggle({ type: ToggleType.Switch, isOn: this.compareWifi }).enabled(!this.busy)
            .onChange((value: boolean) => { this.compareWifi = value; this.result = ''; })
        }.width('100%')
        Button(this.busy ? '停止' : '开始本机检查').width('100%')
          .onClick(() => { if (this.busy) { this.cancel(); } else { this.check(); } })
        Text(this.result).fontSize(15).width('100%').lineHeight(26)
        Text('只测试连接，不发送调试指令。TCP 连通不代表已授权安装。切到后台即取消。')
          .fontSize(14).fontColor('#657380')
      }.padding(24).width('100%').constraintSize({ maxWidth: 520 })
    }.width('100%').height('100%')
  }
}
