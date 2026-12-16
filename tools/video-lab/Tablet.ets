import { connection } from '@kit.NetworkKit';
import lab from 'libmoonbridge.so';

@Entry
@Component
struct VideoLabPage {
  @State status: string = '';
  private timer: number = -1;
  private epoch: number = 0;

  aboutToAppear(): void {
    this.timer = setInterval(() => {
      const next = lab.probe(0, 0);
      if (next !== '') { this.status = next; }
    }, 500);
  }

  aboutToDisappear(): void {
    this.epoch++;
    clearInterval(this.timer);
    lab.probe(2, 0);
  }

  private async start(): Promise<void> {
    const epoch = ++this.epoch;
    try {
      for (const network of await connection.getAllNets()) {
        const caps = await connection.getNetCapabilities(network);
        if (caps.bearerTypes.includes(connection.NetBearType.BEARER_WIFI) &&
          !caps.bearerTypes.includes(connection.NetBearType.BEARER_VPN) && epoch === this.epoch) {
          this.status = lab.probe(1, network.netId);
          return;
        }
      }
      this.status = '请连接 Wi-Fi';
    } catch (_) {
      this.status = '无法读取 Wi-Fi 状态';
    }
  }

  build() {
    Column({ space: 20 }) {
      Text('LinkDesk 传输测试').fontSize(26).fontWeight(FontWeight.Bold)
      Text('USB 交换一次性连接参数，Wi-Fi 接收合成数据。不会采集屏幕、声音或键鼠。').fontSize(16)
      Text(this.status || '等待开始').fontSize(20).fontColor('#93431C')
      Row({ space: 24 }) {
        Button('开始传输测试').backgroundColor('#AC431C').onClick(() => { this.start(); })
        Button('停止测试').backgroundColor('#51545D').onClick(() => {
          this.epoch++;
          lab.probe(2, 0);
        })
      }
    }.justifyContent(FlexAlign.Center).width('100%').height('100%').padding(24)
  }
}
