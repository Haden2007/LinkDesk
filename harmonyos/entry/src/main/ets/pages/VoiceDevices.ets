import { common } from '@kit.AbilityKit';
import { AVCastPicker, AVCastPickerColorMode, AVCastPickerState } from '@kit.AVSessionKit';
import { VoiceDevice, VoiceDeviceList, VoiceRoutes, VoiceRouteView } from '../common/VoiceRoutes';
import { VoiceDeviceLease, VoiceSession } from '../common/VoiceSession';
import { HarmonyVoicePort } from '../services/VoiceRoutePort';

@Component
export struct VoiceDevices {
  session?: VoiceSession;
  @Prop mode: number = 1;
  @Prop @Watch('refresh') muted: boolean = false;
  @State private view: VoiceRouteView = new VoiceRouteView();
  @State private expanded: number = 0;
  private routes?: VoiceRoutes;
  private renderView: (view: VoiceRouteView) => void = (view: VoiceRouteView) => { this.view = view; };

  aboutToAppear(): void {
    try {
      const context = this.getUIContext().getHostContext() as common.UIAbilityContext;
      const routes = this.session?.callDevices((mode: number): VoiceDeviceLease =>
        new VoiceRoutes(new HarmonyVoicePort(context), mode));
      if (routes instanceof VoiceRoutes) {
        this.routes = routes;
        routes.attach(this.renderView);
      }
    } catch (_) {
      this.view.notice = '暂时无法读取音频设备，通话由系统选路。';
    }
  }

  aboutToDisappear(): void {
    this.routes?.detach(this.renderView);
    this.routes = undefined;
  }

  private refresh(): void {
    this.routes?.refresh();
  }

  @Builder
  systemPickerLabel() {
    Text('切换').fontSize(13).fontColor('#FFE0CA').textAlign(TextAlign.Center)
      .width(54).height(32).borderRadius(16).backgroundColor('#353338')
  }

  @Builder
  deviceRow(input: boolean, list: VoiceDeviceList) {
    Column({ space: 5 }) {
      Row({ space: 6 }) {
        Column({ space: 3 }) {
          Text(input ? (this.muted ? '麦克风 · 已静音' : '麦克风') : '扬声器')
            .fontSize(12).fontColor('#D6D3D8')
          Text(list.current.label).fontSize(14).fontColor(Color.White)
            .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        if (this.view.enhanced && list.options.length > 1 && list.contains(list.current.key)) {
          Button(this.expanded === (input ? 1 : 2) ? '收起' : '切换')
            .fontSize(13).fontColor('#FFE0CA').width(54).height(32).padding(0).borderRadius(16)
            .backgroundColor('#353338').focusable(false).enabled(!this.view.busy)
            .onClick(() => {
              const row = input ? 1 : 2;
              this.expanded = this.expanded === row ? 0 : row;
            })
        } else if (!input && this.view.picker) {
          AVCastPicker({
            sessionType: 'voice_call', colorMode: AVCastPickerColorMode.DARK,
            customPicker: this.systemPickerLabel,
            onStateChange: (state: AVCastPickerState) => {
              if (state === AVCastPickerState.STATE_DISAPPEARING) { this.refresh(); }
            }
          }).width(54).height(32).focusable(false)
        }
      }.width('100%')
      if (this.view.enhanced && list.options.length > 1 && list.contains(list.current.key) &&
        this.expanded === (input ? 1 : 2)) {
        ForEach(list.options, (device: VoiceDevice) => {
          Button({ type: ButtonType.Normal }) {
            Row({ space: 8 }) {
              Text(device.label).fontSize(13).fontColor(Color.White).layoutWeight(1)
                .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
              if (device.key === list.current.key) { Text('✓').fontColor('#FFB580').fontSize(15) }
            }.width('100%').padding({ left: 12, right: 12, top: 9, bottom: 9 })
          }.width('100%').borderRadius(12).backgroundColor('#36353A').padding(0)
            .focusable(false).enabled(!this.view.busy)
            .onClick(() => {
              this.expanded = 0;
              this.routes?.select(input, device.key);
            })
        }, (device: VoiceDevice) => device.key + '/' + device.label + '/' + list.current.key)
      }
    }.width('100%')
  }

  build() {
    Column({ space: 10 }) {
      this.deviceRow(true, this.view.input)
      if (this.mode === 1) { this.deviceRow(false, this.view.output) }
      if (this.view.notice.length > 0) {
        Text(this.view.notice).fontSize(12).fontColor('#FFD099')
      } else if (!this.view.enhanced) {
        Text(this.view.picker ? '麦克风跟随系统通话设备。' : '设备由系统管理，可在系统中切换。')
          .fontSize(12).fontColor('#D6D3D8')
      } else {
        Text('切换会影响 LinkDesk，通话结束时会尝试恢复原设备。').fontSize(12).fontColor('#D6D3D8')
      }
    }.width('100%').padding(10).alignItems(HorizontalAlign.Start).borderRadius(12).backgroundColor('#29292D')
  }
}
