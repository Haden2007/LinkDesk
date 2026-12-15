import moonbridge from 'libmoonbridge.so';

interface ReviewPackage {
  Bundle: string;
  Version: number;
  Digest: string;
  Challenge: string;
}

interface ReviewEvent {
  State: string;
  Answer: string;
  Manifest?: ReviewPackage;
}

@Entry
@Component
struct ReviewPage {
  @State code: string = '';
  @State status: string = '';
  @State pending: boolean = false;
  @State reply: string = '';
  @State offer?: ReviewPackage = undefined;
  private timer: number = -1;

  onPageHide(): void { this.stop(); }
  aboutToDisappear(): void { this.stop(); }

  private stop(): void {
    if (this.pending) { this.update(3); }
    this.code = '';
  }

  private update(op: number): void {
    const arg = op === 1 ? this.code.trim() : op === 2 ? this.offer?.Challenge ?? '' : '';
    const info = JSON.parse(moonbridge.hapReview(op, arg)) as ReviewEvent;
    if (op === 1) { this.code = ''; }
    this.offer = info.State === 'review' ? info.Manifest : undefined;
    this.pending = ['connecting', 'answer', 'installing', 'review'].includes(info.State);
    this.reply = info.State === 'answer' ? info.Answer : '';
    switch (info.State) {
      case 'connecting': this.status = '正在连接电脑…'; break;
      case 'review': this.status = '请与电脑上的安装信息核对'; break;
      case 'installing': this.status = '电脑正在调用本地 SDK，请留在此页'; break;
      case 'answer': this.status = '长按复制确认码，粘贴到电脑本次安装窗口'; break;
      case 'invalid': this.status = '请使用电脑本次生成的 LD4-O- 邀请'; break;
      case 'complete': this.status = '电脑已回读并确认新版本'; break;
      case 'cancelled': this.status = '已取消。若系统已接收安装包，请核对版本。'; break;
      default: this.status = '未确认安装结果，请检查电脑和设备上的版本'; break;
    }
    if (this.pending && this.timer < 0) {
      this.timer = setInterval(() => this.update(0), 250);
    } else if (!this.pending && this.timer >= 0) {
      clearInterval(this.timer);
      this.timer = -1;
    }
  }

  build() {
    Scroll() {
      Column({ space: 16 }) {
        Text('确认本次安装').fontSize(23).fontWeight(FontWeight.Bold)
        Text('仅适用于电脑已通过华为调试工具连接本机的场景。请在自己的电脑上创建邀请，90 秒内有效。')
        if (!this.pending) {
          TextInput({ text: this.code, placeholder: '粘贴本次安装邀请' })
            .type(InputType.Password).maxLength(12000)
            .onChange((v: string) => { this.code = v; })
          Button('查看安装请求').width('100%').enabled(this.code.trim().startsWith('LD4-O-'))
            .onClick(() => this.update(1))
        }
        Text(this.status).fontSize(15)
        if (this.reply.length > 0) {
          Text(this.reply).fontSize(12).wordBreak(WordBreak.BREAK_ALL).copyOption(CopyOptions.LocalDevice)
        }
        if (this.offer) {
          Text(this.offer.Bundle).fontSize(19).fontWeight(FontWeight.Medium)
          Text('版本码 ' + this.offer.Version)
          Text('SHA-256  ' + this.offer.Digest).fontSize(14).wordBreak(WordBreak.BREAK_ALL)
          Button('仅同意本次安装').width('100%').onClick(() => this.update(2))
        }
        if (this.pending) {
          Button('取消').width('100%').onClick(() => this.stop())
        }
        Text('离开页面会取消请求。系统已开始的安装可能继续。此功能不会开启无线调试。')
          .fontSize(14).fontColor('#657380')
      }.padding(24).width('100%').constraintSize({ maxWidth: 520 })
    }.width('100%').height('100%')
  }
}
