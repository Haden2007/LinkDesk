import { router } from '@kit.ArkUI';
import { AppTheme } from '../common/AppTheme';

@Entry
@Component
struct HelpPage {

  aboutToAppear(): void {
  }
  @StorageLink('lightTheme') lightTheme: boolean = true;
  pageTransition() {
    PageTransitionEnter({ duration: 0, curve: Curve.Linear })
    PageTransitionExit({ duration: 0, curve: Curve.Linear })
  }

  build() {
    Column() {
      Row() {
        Text('←')
          .fontSize(30)
          .fontColor($r('app.color.app_text'))
          .padding({ left: 16, right: 16 })
          .onClick(() => {
            router.back();
          })
        Text('帮助').fontSize(20).fontColor($r('app.color.app_text')).layoutWeight(1)
      }
      .width('100%')
      .height(65)

      Scroll() {
        Column({ space: 16 }) {
          Text('快速开始').fontSize(17).fontColor($r('app.color.app_primary')).width('100%')
          Text('1. 在电脑上打开 LinkDesk，启动被控服务\n' +
            '2. 局域网使用电脑的局域网地址。跨网使用可从手机访问的电脑公网 IPv6 地址\n' +
            '3. 点首页右上角 + 输入地址，或输入格式为 LD6:公网IPv6 的直连码\n' +
            '4. 点击电脑卡片完成配对：客户端显示 4 位 PIN，在电脑端输入\n' +
            '5. 进入应用列表，点击应用开始串流').fontSize(14).fontColor($r('app.color.app_text')).width('100%')

          Text('校园网或跨网 UDP 直连').fontSize(17).fontColor($r('app.color.app_primary')).width('100%')
          Text('1. 在被控电脑打开「异地连接 → 使用连接码」，生成 IPv6 或 IPv4 邀请。\n' +
            '2. 在鸿蒙端「远程协助」粘贴邀请码，点「开始远控」。\n' +
            '3. 将鸿蒙端的确认码粘贴回电脑，点「确认连接」。\n' +
            '4. 直连建立后，按提示完成首次 PIN 配对，再点「进入桌面」。')
            .fontSize(14).fontColor($r('app.color.app_text')).width('100%')

          Text('串流操作').fontSize(17).fontColor($r('app.color.app_primary')).width('100%')
          Text('• 单指移动：控制鼠标\n' +
            '• 单指点击：鼠标左键\n' +
            '• 双指上下滑动：滚轮\n' +
            '• 串流画面接收外接键盘、鼠标点击和滚轮\n' +
            '• 返回手势：断开串流').fontSize(14).fontColor($r('app.color.app_text')).width('100%')

          Text('常见问题').fontSize(17).fontColor($r('app.color.app_primary')).width('100%')
          Text('• 配对失败：确认 PIN 输入正确，且电脑上允许了配对请求\n' +
            '• 异地连接失败：检查电脑被控服务是否监听 IPv6，以及两边网络是否允许直连\n' +
            '• 画面卡顿：降低分辨率/帧率或码率\n' +
            '• 没有声音：检查手机媒体音量和当前音频输出').fontSize(14).fontColor($r('app.color.app_text_dim')).width('100%')
        }
        .width('100%')
        .padding(20)
      }
      .layoutWeight(1)
      .width('100%')
    }
    .width('100%')
    .height('100%')
    .backgroundColor($r('app.color.app_background'))
    .expandSafeArea([SafeAreaType.SYSTEM], [SafeAreaEdge.BOTTOM])
  }
}
