import {deviceProtocol} from './device-protocol';
// Closed, content-free attribution for the experimental owned Simulator path.
export const iosVersions = {appium: '3.8.0', xcuitest: '10.43.1'} as const;
export const iosRuntimeType = 'application/vnd.9l.ios-runtime+json';
export type IOSRuntime = {
  bundleId: string; appSHA256: string; version: string; build: string;
  runtime: string; deviceType: string; os: string; architecture: string;
  xcode: string; worker: string;
  viewportWidth: string; viewportHeight: string;
} & ({appium: string; xcuitest: string; deviceProtocol?: never; agentSHA256?: never}
  | {deviceProtocol: typeof deviceProtocol; agentSHA256: string; appium?: never; xcuitest?: never});
const commonKeys = ['bundleId', 'appSHA256', 'version', 'build', 'runtime', 'deviceType', 'os',
  'architecture', 'xcode', 'worker', 'viewportWidth', 'viewportHeight'] as const;

export const iosRuntimeKeys = [...commonKeys, 'appium', 'xcuitest'] as const;
const nativeKeys = [...commonKeys, 'deviceProtocol', 'agentSHA256'] as const;

export function validIOSRuntime(value: unknown): value is IOSRuntime {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  const r = value as Record<string, unknown>;
  const native = Object.hasOwn(r, 'deviceProtocol');
  const keys = native ? nativeKeys : iosRuntimeKeys;
  if (Object.keys(r).length !== keys.length || keys.some(key => typeof r[key] !== 'string')) return false;
  const v = r as Record<string, string>;
  const version = /^[0-9]{1,3}(\.[0-9]{1,5}){0,3}$/;
  // CFBundleVersion and CFBundleShortVersionString are period-separated
  // integers of any practical length (CI build numbers, 20261121, 2026.11.0).
  const appVersion = /^[0-9]{1,10}(\.[0-9]{1,10}){0,3}$/;
  return /^[A-Za-z][A-Za-z0-9-]*(\.[A-Za-z0-9-]+)+$/.test(v.bundleId) && v.bundleId.length <= 200 &&
    /^[a-f0-9]{64}$/.test(v.appSHA256) && /^[a-f0-9]{64}$/.test(v.worker) &&
    appVersion.test(v.version) && appVersion.test(v.build) && version.test(v.os) && version.test(v.xcode) &&
    /^com\.apple\.CoreSimulator\.SimRuntime\.iOS-[0-9]{1,3}(-[0-9]{1,5}){1,2}$/.test(v.runtime) &&
    v.runtime === `com.apple.CoreSimulator.SimRuntime.iOS-${v.os.replaceAll('.', '-')}` &&
    /^com\.apple\.CoreSimulator\.SimDeviceType\.[A-Za-z0-9-]{1,80}$/.test(v.deviceType) &&
    ['arm64', 'x86_64'].includes(v.architecture) &&
    (native ? v.deviceProtocol === deviceProtocol && /^[a-f0-9]{64}$/.test(v.agentSHA256)
      : v.appium === iosVersions.appium && v.xcuitest === iosVersions.xcuitest) &&
    /^[1-9][0-9]{0,4}$/.test(v.viewportWidth) && /^[1-9][0-9]{0,4}$/.test(v.viewportHeight);
}
