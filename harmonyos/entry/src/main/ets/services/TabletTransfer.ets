import { common } from '@kit.AbilityKit';
import { fileIo as fs, fileUri, picker } from '@kit.CoreFileKit';
import { util } from '@kit.ArkTS';
import moonbridge from 'libmoonbridge.so';

const MAX_FILE_BYTES = 32 * 1024 * 1024 * 1024;
const WAIT_FOR_USER_MS = 5 * 60 * 1000;
export const MAX_TEXT_BYTES = 16384;

// Match the Windows UTF-8 byte limit, including line breaks and non-BMP text.
// Reject invalid text instead of clipping a pasted message or splitting an emoji.
export function transferTextSize(text: string): number {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code === 0 || (code >= 0xdc00 && code <= 0xdfff)) { return -1; }
    if (code >= 0xd800 && code <= 0xdbff) {
      if (i + 1 >= text.length) { return -1; }
      const next = text.charCodeAt(++i);
      if (next < 0xdc00 || next > 0xdfff) { return -1; }
      bytes += 4;
    } else {
      bytes += code < 128 ? 1 : code < 2048 ? 2 : 3;
    }
  }
  return bytes;
}

export function validBatchName(name: string): boolean {
  return name.length > 0 && !/[\x00-\x1f\\/:*?"<>|]/.test(name) && !/[. ]$/.test(name) &&
    !/^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)/i.test(name);
}

export function transferReason(op: string, reason: string): string {
  switch (reason) {
    case 'clipboardUnavailable':
      return op === 'readText' ? '请先在电脑上点「共享剪贴板文字」' : '请先在电脑上点「允许接收一段文字」';
    case 'uploadUnavailable':
      return op === 'uploadBatch' || op === 'uploadFolder' ?
        '请先在电脑上点「允许接收文件夹」' : '请先在电脑上点「允许接收文件」';
    case 'fileUnavailable':
      return op === 'downloadFolder' ? '请先在电脑上选择共享文件夹，等打包完成后再接收' : '请先在电脑上点「选择共享文件」';
    case 'invalidText': return '文字不能为空，且不能超过 16 KB';
    case 'disconnected': return op === 'sendText' || op.startsWith('upload') ?
      '直连已断开，请在电脑上确认是否收到后再试' : '直连已断开，请重新连接后再传输';
    case 'expired': return '传输结果已过期，请先在电脑上确认是否已收到';
    case 'busy': return '上一项传输正在结束，请稍后重试';
    case 'controlRequired': return '请在原生直连的远程控制模式下收发文字';
    case 'timeout': return '传输超时，请检查网络后重试';
    case 'fileIntegrity':
    case 'fileInvalid': return '文件校验失败，未保存文件';
    case 'exists': return '目标位置已有同名文件，请换一个保存位置';
    case 'fileSource':
    case 'storage': return '临时文件不可用，请检查存储空间后重新选择';
    case 'folderUnavailable': return '文件名不兼容或重复，请检查后重新选择';
    case 'folderTooLarge': return '文件总大小超过 32 GB';
    case 'folderUnsupported': return '电脑版本不支持接收文件夹，请更新后重试';
    case 'unsupported': return '当前安装包不支持此传输方式，请更新 LinkDesk';
    default: return '传输未完成，请检查网络、电脑端授权和可用空间';
  }
}

interface TransferRequest {
  Op: string;
  ID: string;
  Dir?: string;
  Folder?: string;
  Text?: string;
}

interface TransferReply {
  State: string;
  Percent?: number;
  Reason?: string;
  Text?: string;
}

interface TransferTunnel {
  State: string;
  Value?: string;
}

export function nativeTextAvailable(): boolean {
  try {
    const tunnel = JSON.parse(moonbridge.directPoll()) as TransferTunnel;
    return tunnel.State === 'connected' && !(tunnel.Value ?? '').toLowerCase().includes('iroh');
  } catch (error) {
    return false;
  }
}

export class TransferView {
  phase: string = 'idle';
  message: string = '';
  percent: number = 0;
  preview: string = '';
  operation: string = '';
}

class TransferTask {
  op: string = '';
  epoch: number = -1;
  directory: string = '';
  folder: string = '';
  selectedFolder: string = '';
  copySignal?: fs.TaskSignal;
  id: string = '';
  cancelled: boolean = false;
  disconnected: boolean = false;
  expiry: number = -1;
}

function transferID(): string {
  return util.generateRandomUUID().replace(/-/g, '').toLowerCase();
}

function nativeTransfer(request: TransferRequest, streamStart: boolean = false): TransferReply {
  try {
    return JSON.parse(moonbridge.directTransfer(JSON.stringify(request), streamStart)) as TransferReply;
  } catch (error) {
    return { State: 'error', Reason: 'unsupported' };
  }
}

function fileOperation(op: string): boolean {
  return op === 'upload' || op === 'uploadBatch' || op === 'uploadFolder' ||
    op === 'download' || op === 'downloadFolder';
}

async function removeStage(dir: string): Promise<void> {
  // Never remove a picker URI. The only removable directory is our private
  // random cache child, created for this one user action.
  if (!/\/cache\/ld-transfer-[a-f0-9]{32}$/.test(dir)) { return; }
  try { await fs.rmdir(dir); } catch (error) {}
}

// An OS kill can bypass all lifecycle hooks. Only prune our own old staging
// directories (mtime is seconds in CoreFileKit), never other app cache files.
export async function pruneTransferCache(cache: string): Promise<void> {
  if (!cache.endsWith('/cache')) { return; }
  try {
    const names = await fs.listFile(cache);
    for (const name of names) {
      if (!/^ld-transfer-[a-f0-9]{32}$/.test(name)) { continue; }
      const dir = cache + '/' + name;
      try {
        const stat = await fs.lstat(dir);
        if (stat.isDirectory() && stat.mtime < Date.now() / 1000 - 86400) { await removeStage(dir); }
      } catch (error) {}
    }
  } catch (error) {}
}

// The page owns this object so a tab change does not destroy an in-flight
// operation. A connection epoch also invalidates outstanding picker promises.
export class TabletTransfer {
  // Index can remain alive under StreamPage. Keep a single owner all the way
  // through picker selection, pause, result polling and save/discard.
  private static owner?: TabletTransfer;
  private getEpoch: () => number = () => -1;
  private render: (view: TransferView) => void = () => {};
  private task?: TransferTask;
  private view: TransferView = new TransferView();
  private streamText: boolean = false;

  bind(epoch: () => number, render: (view: TransferView) => void, streamText: boolean = false): void {
    this.getEpoch = epoch;
    this.render = render;
    this.streamText = streamText;
    this.render(this.view);
  }

  occupied(): boolean {
    return TabletTransfer.owner !== undefined && TabletTransfer.owner !== this;
  }

  canAccess(): boolean {
    return !this.occupied() && this.getEpoch() >= 0;
  }

  detach(): void {
    this.render = () => {};
    this.getEpoch = () => -1;
    this.disconnect();
  }

  private show(phase: string, message: string, percent: number = 0, preview: string = ''): void {
    const view = new TransferView();
    view.phase = phase;
    view.operation = this.task?.op ?? '';
    view.message = message;
    view.percent = Math.max(0, Math.min(100, Math.floor(percent)));
    view.preview = preview;
    this.view = view;
    this.render(view);
  }

  private finish(task: TransferTask, message: string, preview: string = ''): void {
    if (task.expiry >= 0) { clearTimeout(task.expiry); }
    removeStage(task.directory);
    if (this.task !== task) { return; }
    this.task = undefined;
    if (TabletTransfer.owner === this) { TabletTransfer.owner = undefined; }
    this.show('idle', message, 0, preview);
  }

  private interrupted(task: TransferTask): boolean {
    if (this.task !== task) { return true; }
    if (task.disconnected || task.epoch !== this.getEpoch()) {
      this.finish(task, transferReason(task.op, 'disconnected'));
      return true;
    }
    if (task.cancelled) {
      this.finish(task, task.op === 'sendText' ? '已停止等待，请在电脑上确认是否收到' : '已取消传输');
      return true;
    }
    return false;
  }

  disconnect(): void {
    const task = this.task;
    if (!task) {
      if (this.view.preview.length > 0) { this.show('idle', ''); }
      return;
    }
    task.disconnected = true;
    this.cancel();
  }

  clearPreview(): void {
    if (!this.task) { this.show('idle', ''); }
  }

  cancel(): void {
    const task = this.task;
    if (!task || task.cancelled) { return; }
    if (task.id.length > 0) {
      // A queued, already completed text response can race the close button.
      // Drop that preview even if cancellation arrived too late at the peer.
      // For files the worker owns the commit decision and reports its result.
      if (!fileOperation(task.op)) { task.cancelled = true; }
      nativeTransfer({ Op: 'cancel', ID: task.id });
      this.show('stopping', '正在结束传输…', this.view.percent);
    } else {
      task.cancelled = true;
      if (this.view.phase === 'staging' || this.view.phase === 'saving') {
        this.show('stopping', '正在结束传输…');
        try { task.copySignal?.cancel(); } catch (error) {}
      } else {
        this.interrupted(task);
      }
    }
  }

  pause(): void {
    const task = this.task;
    if (!task || !task.id || !fileOperation(task.op) || this.view.phase !== 'running') { return; }
    const reply = nativeTransfer({ Op: 'pause', ID: task.id });
    if (reply.State === 'finishing') { this.show('stopping', '正在暂停…', this.view.percent); }
  }

  resume(): void {
    const task = this.task;
    if (!task || (this.view.phase !== 'paused' && this.view.phase !== 'retry') || this.interrupted(task)) { return; }
    clearTimeout(task.expiry);
    this.exchange(task).catch(() => {
      if (!this.interrupted(task)) { this.finish(task, transferReason(task.op, 'failed')); }
    });
  }

  private waitForUser(task: TransferTask, phase: string, message: string, percent: number): void {
    this.show(phase, message, percent);
    task.expiry = setTimeout(() => {
      if (this.task === task) { this.finish(task, '等候已超时，请重新选择'); }
    }, WAIT_FOR_USER_MS);
  }

  async start(context: common.UIAbilityContext, op: string, text: string = ''): Promise<void> {
    const epoch = this.getEpoch();
    if (this.task || epoch < 0) { return; }
    if (this.streamText && op !== 'readText' && op !== 'sendText') { return; }
    if (this.occupied()) { this.show('idle', '另一页面正在传输，请先完成或取消'); return; }
    if (op === 'sendText') {
      const size = transferTextSize(text);
      if (size <= 0 || size > MAX_TEXT_BYTES) {
        this.show('idle', transferReason(op, 'invalidText'));
        return;
      }
    } else if (op !== 'readText' && !fileOperation(op)) { return; }
    const task = new TransferTask();
    task.op = op;
    task.epoch = epoch;
    this.task = task;
    TabletTransfer.owner = this;
    try {
      if (fileOperation(op)) {
        const upload = op === 'upload' || op === 'uploadBatch' || op === 'uploadFolder';
        let selected: string[] = [];
        if (upload) {
          this.show('picking', op === 'uploadFolder' ? '请选择要发送的文件夹' : '请选择要发送的文件');
          const options = new picker.DocumentSelectOptions();
          options.maxSelectNumber = op === 'uploadBatch' ? 100 : 1;
          if (op === 'uploadFolder') {
            if (!canIUse('SystemCapability.FileManagement.UserFileService.FolderSelection')) {
              this.finish(task, '此设备不支持选取文件夹，请改用「发送多个文件」');
              return;
            }
            options.selectMode = picker.DocumentSelectMode.FOLDER;
          }
          selected = await new picker.DocumentViewPicker(context).select(options);
          if (this.interrupted(task)) { return; }
          if (selected.length === 0) { this.finish(task, '已取消选择'); return; }
          if (op === 'uploadFolder') {
            task.folder = new fileUri.FileUri(selected[0]).name;
            if (!validBatchName(task.folder)) {
              this.finish(task, '请选择有名称的文件夹，名称需兼容 Windows');
              return;
            }
            task.selectedFolder = selected[0];
            this.waitForUser(task, 'confirm', '将发送「' + task.folder + '」中的全部文件和子文件夹。请确认内容。', 0);
            return;
          }
          if (op === 'uploadBatch' && (selected.length < 2 || selected.length > 100)) {
            this.finish(task, '请选 2 至 100 个文件。单个文件请用「发送文件」');
            return;
          }
        }
        this.show('staging', '正在准备文件…');
        const dir = context.cacheDir + '/ld-transfer-' + transferID();
        await fs.mkdir(dir);
        task.directory = dir;
        if (this.interrupted(task)) { return; }
        if (upload && !await this.stageSelected(task, selected)) { return; }
        if (this.interrupted(task)) { return; }
      }
      await this.exchange(task, text);
    } catch (error) {
      if (!this.interrupted(task)) {
        this.finish(task, '暂时无法读取文件，请检查选择的文件和存储空间');
      }
    }
  }

  async confirmFolder(context: common.UIAbilityContext): Promise<void> {
    const task = this.task;
    if (!task || this.view.phase !== 'confirm' || this.interrupted(task)) { return; }
    clearTimeout(task.expiry);
    this.show('staging', '正在准备文件夹…');
    let overLimit = false;
    try {
      const dir = context.cacheDir + '/ld-transfer-' + transferID();
      await fs.mkdir(dir);
      task.directory = dir;
      await fs.mkdir(dir + '/files');
      if (this.interrupted(task)) { return; }
      const signal = new fs.TaskSignal();
      task.copySignal = signal;
      const update = (p: fs.Progress): void => {
        if (this.task !== task || !task.copySignal || task.cancelled) { return; }
        if (p.totalSize > MAX_FILE_BYTES || p.processedSize > MAX_FILE_BYTES) {
          overLimit = true;
          try { signal.cancel(); } catch (error) {}
        } else if (p.totalSize > 0) {
          const percent = Math.floor(p.processedSize * 100 / p.totalSize);
          if (percent !== this.view.percent) { this.show('staging', '正在准备文件夹…', percent); }
        }
      };
      await fs.copy(task.selectedFolder, fileUri.getUriFromPath(dir + '/files'),
        { copySignal: signal, progressListener: update });
      task.copySignal = undefined;
      task.selectedFolder = '';
      if (this.interrupted(task)) { return; }
      if (overLimit) { this.finish(task, transferReason(task.op, 'folderTooLarge')); return; }
      await this.exchange(task);
    } catch (error) {
      if (!this.interrupted(task)) {
        this.finish(task, overLimit ? transferReason(task.op, 'folderTooLarge') :
          '无法读取这个文件夹，请检查可用空间或改用「发送多个文件」');
      }
    }
  }

  private async stageSelected(task: TransferTask, selected: string[]): Promise<boolean> {
    try {
      const batch = task.op === 'uploadBatch';
      const names: string[] = [];
      if (batch) {
        for (const uri of selected) {
          const name = new fileUri.FileUri(uri).name;
          if (!validBatchName(name) || names.some((other: string) => other.toUpperCase() === name.toUpperCase())) {
            this.finish(task, transferReason(task.op, 'folderUnavailable'));
            return false;
          }
          names.push(name);
        }
        await fs.mkdir(task.directory + '/files');
      }
      let total = 0;
      for (let i = 0; i < selected.length; i++) {
        if (this.interrupted(task)) { return false; }
        const path = task.directory + (batch ? '/files/' + names[i] : '/payload');
        const input = await fs.open(selected[i], fs.OpenMode.READ_ONLY);
        try {
          const info = await fs.stat(input.fd);
          total += info.size;
          if (!info.isFile() || info.size < 0 || total > MAX_FILE_BYTES) {
            this.finish(task, '请选择普通文件，总大小不能超过 32 GB');
            return false;
          }
          const output = await fs.open(path, fs.OpenMode.WRITE_ONLY | fs.OpenMode.CREATE);
          try {
            const buffer = new ArrayBuffer(Math.min(1024 * 1024, info.size));
            let copied = 0;
            let progress = -1;
            while (copied < info.size) {
              if (task.cancelled || task.disconnected || this.getEpoch() !== task.epoch) { break; }
              const n = await fs.read(input.fd, buffer, { length: Math.min(buffer.byteLength, info.size - copied) });
              if (n <= 0) { throw new Error('short read'); }
              let offset = 0;
              while (offset < n) {
                const chunk = offset === 0 ? buffer : buffer.slice(offset, n);
                const written = await fs.write(output.fd, chunk, { length: n - offset });
                if (written <= 0) { throw new Error('short write'); }
                offset += written;
              }
              copied += n;
              const percent = Math.floor(100 * (i + copied / info.size) / selected.length);
              if (percent !== progress && !task.cancelled && !task.disconnected) {
                this.show('staging', '正在准备文件 ' + (i + 1) + '/' + selected.length, percent);
                progress = percent;
              }
            }
            const after = await fs.stat(input.fd);
            if (after.size !== info.size || after.mtime !== info.mtime) { throw new Error('source changed'); }
          } finally {
            await fs.close(output);
          }
        } finally {
          await fs.close(input);
        }
      }
      return true;
    } catch (error) {
      if (!this.interrupted(task)) {
        this.finish(task, '文件读取失败，请确认文件未被修改且设备存储空间充足');
      }
      return false;
    }
  }

  private async exchange(task: TransferTask, text: string = ''): Promise<void> {
    const op = task.op;
    const running = op === 'readText' ? '正在接收文字…' : op === 'sendText' ? '正在发送文字…' :
      op === 'upload' ? '正在发送文件…' :
        op === 'uploadBatch' || op === 'uploadFolder' ? '正在打包并发送…' : '正在接收文件…';
    task.id = transferID();
    this.show('running', running);
    let reply = nativeTransfer({ Op: op, ID: task.id, Dir: task.directory, Text: text, Folder: task.folder },
      this.streamText);
    while (reply.State === 'running' || reply.State === 'verifying' || reply.State === 'finishing') {
      const percent = reply.Percent ?? 0;
      if (this.view.phase !== 'stopping') {
        if (reply.State === 'verifying' && this.view.phase !== 'verifying') {
          this.show('verifying', '正在校验文件…', percent);
        } else if (reply.State === 'running' && percent !== this.view.percent) {
          this.show('running', running, percent);
        }
      }
      await new Promise<void>((resolve: () => void) => { setTimeout(resolve, fileOperation(op) ? 160 : 60); });
      if (!task.disconnected && task.epoch !== this.getEpoch()) { this.disconnect(); }
      reply = nativeTransfer({ Op: 'poll', ID: task.id });
    }
    task.id = '';
    if (this.interrupted(task)) { return; }
    if (reply.State === 'paused') {
      this.waitForUser(task, 'paused', '已暂停，5 分钟内可继续', reply.Percent ?? 0);
    } else if (reply.State === 'cancelled') {
      this.finish(task, '已取消传输');
    } else if (reply.State !== 'complete') {
      const reason = reply.Reason ?? 'failed';
      const message = transferReason(op, reason);
      // A previously chosen file may take minutes to copy. A late host grant
      // should need one explicit retry, not another selection and local copy.
      // Never replay text or retry across a connection epoch.
      if (fileOperation(op) && (reason === 'uploadUnavailable' || reason === 'fileUnavailable' ||
        reason === 'timeout' || (reason === 'exists' && op.startsWith('upload')))) {
        this.waitForUser(task, 'retry', message + '，5 分钟内可重试', 0);
      } else {
        this.finish(task, message);
      }
    } else if (op === 'readText') {
      this.finish(task, '电脑分享的文字', reply.Text ?? '');
    } else if (op === 'sendText') {
      this.finish(task, '文字已发送到电脑');
    } else if (op === 'upload' || op === 'uploadBatch' || op === 'uploadFolder') {
      this.finish(task, '电脑已接收文件并通过校验');
    } else {
      this.waitForUser(task, 'ready', '校验通过，请在 5 分钟内选择保存位置', 100);
    }
  }

  async save(context: common.UIAbilityContext): Promise<void> {
    const task = this.task;
    if (!task || this.view.phase !== 'ready' || this.interrupted(task)) { return; }
    clearTimeout(task.expiry);
    this.show('saving', '请选择保存位置', 100);
    try {
      const options = new picker.DocumentSaveOptions();
      options.newFileNames = [task.op === 'downloadFolder' ? 'LinkDesk-folder.zip' : 'LinkDesk-download'];
      const selected = await new picker.DocumentViewPicker(context).save(options);
      if (this.interrupted(task)) { return; }
      if (selected.length === 0) {
        this.waitForUser(task, 'ready', '尚未保存，5 分钟内可重新选择位置', 100);
        return;
      }
      const payload = task.directory + '/payload';
      const expected = await fs.stat(payload);
      if (this.interrupted(task)) { return; }
      const output = await fs.open(selected[0], fs.OpenMode.WRITE_ONLY);
      try {
        if ((await fs.stat(output.fd)).size !== 0) {
          this.waitForUser(task, 'ready', '目标文件已有内容，请换一个位置保存', 100);
          return;
        }
        if (this.interrupted(task)) { return; }
        this.show('saving', '正在保存…', 100);
        try {
          await fs.copyFile(payload, output.fd);
          if ((await fs.stat(output.fd)).size !== expected.size) { throw new Error('incomplete save'); }
        } catch (error) {
          // Only undo bytes written to the empty picker document checked
          // above. Never unlink a provider URI or truncate an existing file.
          try { await fs.truncate(output.fd, 0); } catch (rollbackError) {}
          throw new Error('save failed');
        }
      } finally {
        await fs.close(output);
      }
      this.finish(task, '文件已保存');
    } catch (error) {
      if (!this.interrupted(task)) {
        this.waitForUser(task, 'ready', '保存未完成，请检查存储空间或换一个位置重试', 100);
      }
    }
  }
}
