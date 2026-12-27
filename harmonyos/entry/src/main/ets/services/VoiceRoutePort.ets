import { common } from '@kit.AbilityKit';
import { audio } from '@kit.AudioKit';
import { avSession } from '@kit.AVSessionKit';
import { VoiceDevice, VoiceDeviceList, VoiceRoutePort } from '../common/VoiceRoutes';

// Match the native call capturer and renderer. Media input selection does
// not apply to SOURCE_TYPE_VOICE_COMMUNICATION.
const inputInfo: audio.AudioCapturerInfo = {
  source: audio.SourceType.SOURCE_TYPE_VOICE_COMMUNICATION, capturerFlags: 0
};
const outputInfo: audio.AudioRendererInfo = {
  usage: audio.StreamUsage.STREAM_USAGE_VOICE_COMMUNICATION, rendererFlags: 0
};

function deviceKey(device: audio.AudioDeviceDescriptor): string {
  return device.deviceType.toString() + '/' + device.id.toString();
}

function deviceName(device: audio.AudioDeviceDescriptor): string {
  const name = device.displayName || device.name;
  switch (device.deviceType) {
    case audio.DeviceType.MIC: return '内置麦克风';
    case audio.DeviceType.EARPIECE: return '听筒';
    case audio.DeviceType.SPEAKER: return '本机扬声器';
    case audio.DeviceType.WIRED_HEADPHONES:
    case audio.DeviceType.WIRED_HEADSET: return '有线耳机';
    case audio.DeviceType.BLUETOOTH_SCO:
    case audio.DeviceType.BLUETOOTH_A2DP: return name || '蓝牙耳机';
    case audio.DeviceType.USB_HEADSET: return name || 'USB 耳机';
    case audio.DeviceType.USB_DEVICE: return name || 'USB 音频设备';
    default: return name || '外接音频设备';
  }
}

export class HarmonyVoicePort implements VoiceRoutePort {
  enhanced: boolean = false;
  private context: common.UIAbilityContext;
  private routing: audio.AudioRoutingManager;
  private manager?: audio.AudioDeviceEnhanceManager;
  private picker?: avSession.AVSession;
  private changed?: () => void;
  private deviceEvent: (action: audio.DeviceChangeAction) => void = () => { this.changed?.(); };
  private preferredEvent: (list: audio.AudioDeviceDescriptors) => void = () => { this.changed?.(); };

  constructor(context: common.UIAbilityContext) {
    this.context = context;
    const audioManager = audio.getAudioManager();
    this.routing = audioManager.getRoutingManager();
    if (canIUse('SystemCapability.Multimedia.Audio.DeviceEnhance')) {
      try {
        const manager = audioManager.getDeviceEnhanceManager();
        if (manager.isEnhancedRoutingSupported()) {
          this.manager = manager;
          this.enhanced = true;
        }
      } catch (_) {}
    }
  }

  private available(input: boolean): audio.AudioDeviceDescriptors {
    const usage = input ? audio.DeviceUsage.CALL_INPUT_DEVICES : audio.DeviceUsage.CALL_OUTPUT_DEVICES;
    const role = input ? audio.DeviceRole.INPUT_DEVICE : audio.DeviceRole.OUTPUT_DEVICE;
    return this.routing.getAvailableDevices(usage).filter((device: audio.AudioDeviceDescriptor) =>
      device.deviceRole === role && device.deviceType !== audio.DeviceType.INVALID);
  }

  read(input: boolean): VoiceDeviceList {
    const result = new VoiceDeviceList();
    const current = input ? this.routing.getPreferredInputDeviceForCapturerInfoSync(inputInfo) :
      this.routing.getPreferredOutputDeviceForRendererInfoSync(outputInfo);
    if (current.length > 0 && current[0].deviceType !== audio.DeviceType.INVALID) {
      result.current = new VoiceDevice(deviceKey(current[0]), deviceName(current[0]));
    }
    if (this.enhanced) {
      const available = this.available(input);
      for (const device of available) {
        const key = deviceKey(device);
        if (result.contains(key)) { continue; }
        const name = deviceName(device);
        const duplicate = available.some((other: audio.AudioDeviceDescriptor) =>
          deviceKey(other) !== key && deviceName(other) === name);
        const label = duplicate ? name + ' · ' + device.id.toString() : name;
        result.options.push(new VoiceDevice(key, label));
        if (result.current.key === key) { result.current.label = label; }
      }
    }
    return result;
  }

  async select(input: boolean, key: string): Promise<void> {
    const manager = this.manager;
    const target = this.available(input).find((device: audio.AudioDeviceDescriptor) => deviceKey(device) === key);
    if (!manager || !target) { throw new Error('Device unavailable'); }
    if (input) { await manager.selectInputDevice(target); }
    else { await manager.selectOutputDevice(target); }
  }

  observe(changed?: () => void): void {
    if (this.changed) {
      try { this.routing.off('availableDeviceChange', this.deviceEvent); } catch (_) {}
      try { this.routing.off('preferredInputDeviceChangeForCapturerInfo', this.preferredEvent); } catch (_) {}
      try { this.routing.off('preferOutputDeviceChangeForRendererInfo', this.preferredEvent); } catch (_) {}
    }
    this.changed = changed;
    if (!changed) { return; }
    try { this.routing.on('availableDeviceChange', audio.DeviceUsage.ALL_CALL_DEVICES, this.deviceEvent); } catch (_) {}
    try { this.routing.on('preferredInputDeviceChangeForCapturerInfo', inputInfo, this.preferredEvent); } catch (_) {}
    try { this.routing.on('preferOutputDeviceChangeForRendererInfo', outputInfo, this.preferredEvent); } catch (_) {}
  }

  async preparePicker(): Promise<boolean> {
    if (!canIUse('SystemCapability.Multimedia.AVSession.Core') ||
      !canIUse('SystemCapability.Multimedia.AVSession.AVCast')) { return false; }
    this.picker = await avSession.createAVSession(this.context, 'LinkDesk Voice', 'voice_call');
    return true;
  }

  async dispose(): Promise<void> {
    const picker = this.picker;
    this.picker = undefined;
    if (picker) { await picker.destroy(); }
  }
}
