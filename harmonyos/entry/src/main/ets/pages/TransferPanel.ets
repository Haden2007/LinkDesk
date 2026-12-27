import { common } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { MAX_TEXT_BYTES, nativeTextAvailable, TabletTransfer, transferTextSize, TransferView } from '../services/TabletTransfer';

@Component
export struct TransferPanel {
  @Prop @Watch('connectionChanged') available: boolean = false;
  @Prop iroh: boolean = false;
  @Prop compact: boolean = false;
  @Prop status: TransferView = new TransferView();
  model: TabletTransfer = new TabletTransfer();
  @State private section: number = 0;
  @State private draft: string = '';
  @State private draftBytes: number = 0;

  aboutToAppear(): void {
    const op = this.status.operation;
    if (this.compact || this.status.preview || op === 'readText' || op === 'sendText') { this.section = 2; }
    else if (op === 'uploadBatch' || op === 'uploadFolder' || op === 'downloadFolder') { this.section = 1; }
  }

  private connectionChanged(): void {
    if (!this.available) {
      this.draft = '';
      this.draftBytes = 0;
    }
  }

  private start(op: string): void {
    if (!this.available || this.status.phase !== 'idle') { return; }
    this.model.start(this.getUIContext().getHostContext() as common.UIAbilityContext, op,
      op === 'sendText' ? this.draft : '');
  }

  private async copyText(): Promise<void> {
    if (!this.available || !this.status.preview || !this.model.canAccess()) { return; }
    let message = '已复制到本机剪贴板';
    try {
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, this.status.preview);
      const properties = data.getProperty();
      properties.shareOption = pasteboard.ShareOption.LOCALDEVICE;
      data.setProperty(properties);
      await pasteboard.getSystemPasteboard().setData(data);
    } catch (error) {
      message = '复制失败，可以长按文字选取';
    }
    try { this.getUIContext().getPromptAction().showToast({ message: message }); } catch (error) {}
  }

  @Builder
  tab(title: string, index: number) {
    Button(title).height(36).layoutWeight(1).fontSize(14).borderRadius(14)
      .fontColor(this.section === index ? $r('app.color.app_primary') : $r('app.color.app_text_dim'))
      .backgroundColor(this.section === index ? $r('app.color.app_button_bg') : $r('app.color.app_surface'))
      .enabled(this.status.phase === 'idle' || this.section === index)
      .onClick(() => {
        if (this.section !== index) {
          this.model.clearPreview();
          this.section = index;
        }
      })
  }

  @Builder
  button(title: string, primary: boolean, enabled: boolean, action: () => void) {
    Button(title).height(41).layoutWeight(1).borderRadius(13).fontSize(14)
      .padding({ left: 6, right: 6 }).enabled(enabled)
      .fontColor(primary || this.compact ? Color.White : $r('app.color.app_primary'))
      .backgroundColor(this.compact ? (primary ? '#B94812' : '#353338') :
        (primary ? $r('app.color.app_primary') : $r('app.color.app_button_bg')))
      .onClick(action)
  }

  @Builder
  hint(text: string) {
    Text(text).width('100%').fontSize(13).lineHeight(20)
      .fontColor(this.compact ? '#EBE7E5' : $r('app.color.app_text_dim'))
  }

  @Builder
  editor() {
    this.hint(this.compact ? '只传文字，不会粘贴到远程窗口。' : '只发送这里的文字。接收后可先查看，再复制到本机。')
    TextArea({ text: this.draft, placeholder: '输入或粘贴文字' })
      .width('100%').height(this.compact ? 84 : 94).fontSize(15).borderRadius(12)
      .id(this.compact ? 'stream-text-draft' : 'transfer-text-draft')
      .copyOption(CopyOptions.LocalDevice).enableAutoFill(false)
      .placeholderColor(this.compact ? '#C1BBC3' : $r('app.color.app_text_dim'))
      .fontColor(this.compact ? Color.White : $r('app.color.app_text'))
      .backgroundColor(this.compact ? '#353338' : $r('app.color.app_background'))
      .onKeyEvent((event: KeyEvent) => { event.stopPropagation(); })
      .onChange((value: string) => {
        this.draft = value;
        this.draftBytes = transferTextSize(value);
      })
    if (this.draftBytes !== 0) {
      Row() {
        Text(this.draftBytes < 0 ? '含有不支持的字符' : (this.draftBytes > MAX_TEXT_BYTES ?
          '已超过 16 KB，请缩短后再发送' : this.draftBytes + ' / 16384 字节'))
          .fontSize(12).layoutWeight(1).fontColor(this.compact ? '#EBE7E5' : $r('app.color.app_text_dim'))
        Text('清空').fontSize(13).fontColor(this.compact ? '#FFBE94' : $r('app.color.app_primary'))
          .onClick(() => { this.draft = ''; this.draftBytes = 0; })
      }.width('100%')
    }
    Row({ space: 10 }) {
      this.button('接收文字', false, true, () => { this.start('readText'); })
      this.button('发送文字', true, this.draftBytes > 0 && this.draftBytes <= MAX_TEXT_BYTES,
        () => { this.start('sendText'); })
    }.width('100%')
  }

  @Builder
  actions() {
    if (this.section === 0) {
      this.hint('先在电脑上选择共享文件或允许接收文件。单个文件最大 32 GB。')
      Row({ space: 10 }) {
        this.button('接收文件', false, true, () => { this.start('download'); })
        this.button('发送文件', true, true, () => { this.start('upload'); })
      }.width('100%')
    } else if (this.section === 1) {
      this.hint('接收电脑共享的文件夹并保存为 ZIP。发送前请在电脑上点「允许接收文件夹」。')
      Row({ space: 10 }) {
        this.button('接收文件夹', false, true, () => { this.start('downloadFolder'); })
        this.button('发送多个文件', true, true, () => { this.start('uploadBatch'); })
      }.width('100%')
      if (canIUse('SystemCapability.FileManagement.UserFileService.FolderSelection')) {
        Row() {
          this.button('选择整个文件夹发送', false, true, () => { this.start('uploadFolder'); })
        }.width('100%')
      }
    } else {
      this.editor()
    }
  }

  @Builder
  progress() {
    if (this.status.phase === 'running' || this.status.phase === 'staging' || this.status.phase === 'paused') {
      Row({ space: 9 }) {
        Progress({ value: this.status.percent, total: 100, type: ProgressType.Linear })
          .layoutWeight(1).color($r('app.color.app_primary'))
        Text(this.status.percent + '%').fontSize(13).fontColor($r('app.color.app_text_dim'))
      }.width('100%')
    }
    if (this.status.phase === 'ready' || this.status.phase === 'paused' || this.status.phase === 'retry' ||
      this.status.phase === 'confirm' ||
      this.status.phase === 'running' || this.status.phase === 'staging') {
      Row({ space: 10 }) {
        this.button('取消传输', false, true, () => { this.model.cancel(); })
        if (this.status.phase === 'confirm') {
          this.button('确认发送', true, true, () => {
            this.model.confirmFolder(this.getUIContext().getHostContext() as common.UIAbilityContext);
          })
        } else if (this.status.phase === 'running') {
          this.button('暂停', true, true, () => { this.model.pause(); })
        } else if (this.status.phase === 'paused' || this.status.phase === 'retry') {
          this.button(this.status.phase === 'paused' ? '继续传输' : '重试', true, true, () => { this.model.resume(); })
        } else if (this.status.phase === 'ready') {
          this.button('选择保存位置', true, true, () => {
            this.model.save(this.getUIContext().getHostContext() as common.UIAbilityContext);
          })
        }
      }.width('100%')
    }
  }

  build() {
    Column({ space: 12 }) {
      if (this.compact) {
        if (this.available && this.status.phase === 'idle' && !this.status.preview) { this.editor() }
      } else {
        Text('文件与文字').fontSize(19).fontWeight(FontWeight.Medium).fontColor($r('app.color.app_text'))
        if (!this.available) {
          this.hint(this.iroh ? 'iroh 实验连接仅支持桌面串流。传输文件和文字请使用原生连接码。' :
            '连接电脑后，可收发文件和文字。电脑端需先选择共享内容或允许接收。')
        } else {
          Row({ space: 6 }) {
            this.tab('文件', 0)
            this.tab('批量', 1)
            this.tab('文字', 2)
          }.width('100%')
          if (this.status.phase === 'idle' && !this.status.preview) { this.actions() }
        }
      }
      if (this.status.message) { this.hint(this.status.message) }
      if (this.available && this.status.phase === 'running' &&
        (this.status.operation === 'sendText' || this.status.operation === 'readText')) {
        Row() {
          this.button('停止等待', false, true, () => { this.model.cancel(); })
        }.width('100%')
      }
      if (this.available && this.status.preview) {
        Scroll() {
          Text(this.status.preview).fontSize(15).lineHeight(22).width('100%')
            .fontColor(this.compact ? Color.White : $r('app.color.app_text')).copyOption(CopyOptions.LocalDevice)
        }.width('100%').constraintSize({ maxHeight: this.compact ? 130 : 160 }).borderRadius(12)
          .padding(12).backgroundColor(this.compact ? '#353338' : $r('app.color.app_background'))
        Row({ space: 10 }) {
          this.button('关闭预览', false, true, () => { this.model.clearPreview(); })
          this.button('复制到本机', true, true, () => { this.copyText(); })
        }.width('100%')
      } else if (!this.compact && this.available && this.status.phase !== 'idle' && this.section !== 2) {
        this.progress()
      }
    }
    .width('100%').alignItems(HorizontalAlign.Start).padding(this.compact ? 10 : 20)
    .borderRadius(14).backgroundColor(this.compact ? '#4E4C51' : $r('app.color.app_surface'))
  }
}

// Own the compact panel only while this operation section is mounted. A
// changed stream epoch cannot inherit an earlier draft or clipboard preview.
@Component
export struct StreamTextPanel {
  @Prop @Watch('checkAccess') direct: boolean = false;
  @Prop @Watch('checkAccess') viewOnly: boolean = true;
  session: () => number = () => -1;
  localKeys: (active: boolean) => void = () => {};
  private model: TabletTransfer = new TabletTransfer();
  private originalEpoch: number = -1;
  private timer: number = -1;
  @State private notice: string = '正在确认连接…';
  @State private status: TransferView = new TransferView();

  aboutToAppear(): void {
    this.originalEpoch = this.session();
    this.localKeys(true);
    this.model.bind(() => this.eligibleEpoch(), (status: TransferView) => { this.status = status; }, true);
    this.checkAccess();
    this.timer = setInterval(() => { this.checkAccess(); }, 400);
  }

  aboutToDisappear(): void {
    if (this.timer >= 0) { clearInterval(this.timer); this.timer = -1; }
    this.originalEpoch = -1;
    this.model.detach();
    this.localKeys(false);
  }

  private eligibleEpoch(): number {
    if (this.viewOnly || !this.direct || this.originalEpoch < 0 || this.session() !== this.originalEpoch) { return -1; }
    return nativeTextAvailable() ? this.originalEpoch : -1;
  }

  private checkAccess(): void {
    let message = '';
    if (this.viewOnly) { message = '仅观看模式下不收发文字。'; }
    else if (this.eligibleEpoch() < 0) { message = '请使用原生直连建立远控后再试。'; }
    else if (this.model.occupied()) { message = '请先在「远程协助」完成或取消正在进行的传输。'; }
    if (message === this.notice) { return; }
    this.notice = message;
    if (message.length > 0) { this.model.disconnect(); }
  }

  build() {
    Column() {
      if (this.notice.length > 0) {
        Text(this.notice).padding(12).width('100%').fontSize(13).lineHeight(20).fontColor('#FAD5BD')
      } else {
        TransferPanel({ compact: true, available: true, model: this.model, status: this.status })
      }
    }.width('100%')
  }
}
