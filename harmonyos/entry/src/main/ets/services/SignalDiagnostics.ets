import { http } from '@kit.NetworkKit';

// A manual HEAD at the paired service root is independent of both the mailbox
// read and the media connection. HTTP3 is a preference and can fall back.
export async function timeSignalOrigin(origin: string, preferH3: boolean): Promise<string> {
  const label = preferH3 ? '优先 HTTP/3' : '优先 HTTP/2';
  if (!origin.startsWith('https://')) { return label + '　地址不可用'; }
  const request = http.createHttp();
  const began = Date.now();
  try {
    const r = await request.request(origin + '/', {
      method: http.RequestMethod.HEAD,
      usingProtocol: preferH3 ? http.HttpProtocol.HTTP3 : http.HttpProtocol.HTTP2,
      usingCache: false,
      connectTimeout: 5000,
      readTimeout: 6500,
      maxRedirects: 0
    });
    const elapsed = Math.max(0, Date.now() - began);
    const protocol = r.connectionExtraInfo?.networkProtocolName || '协议未知';
    const reused = r.connectionExtraInfo?.isReusedConnection ? '，连接复用' : '';
    return label + '　' + elapsed.toString() + ' ms\n实际 ' + protocol + reused +
      '，状态码 ' + r.responseCode.toString();
  } catch (error) {
    return label + '　未完成（' + Math.max(0, Date.now() - began).toString() + ' ms）';
  } finally {
    request.destroy();
  }
}
