import {lstatSync, readFileSync} from 'node:fs';
import {homedir} from 'node:os';
import {isAbsolute, join} from 'node:path';
import {deviceProtocol} from './device-protocol';

// Read one immutable generation. Callers verify the bytes copied into the
// worker's own scratch directory against this digest before execution.
export function installedDriver(platform: 'android' | 'ios') {
  try {
    const version: string = require('../package.json').version;
    const root = process.env.NINELIVES_DRIVER_DIR || join(homedir(), '.9lives', 'drivers');
    if (!isAbsolute(root) || !/^[a-zA-Z0-9][a-zA-Z0-9.+_-]{0,80}$/.test(version)) throw new Error();
    const dir = join(root, platform, version);
    for (const path of [root, join(root, platform), dir]) {
      if (!lstatSync(path).isDirectory()) throw new Error();
    }
    const manifest = join(dir, 'manifest.json'), stat = lstatSync(manifest);
    if (!stat.isFile() || stat.size > 4096) throw new Error();
    const m = JSON.parse(readFileSync(manifest, 'utf8'));
    if (m.version !== 1 || m.platform !== platform || m.cliVersion !== version || m.deviceProtocol !== deviceProtocol ||
        typeof m.build !== 'string' || !/^build-[0-9]{1,10}$/.test(m.build) ||
        typeof m.sha256 !== 'string' || !/^[a-f0-9]{64}$/.test(m.sha256) ||
        typeof m.sourceSHA256 !== 'string' || !/^[a-f0-9]{64}$/.test(m.sourceSHA256) ||
        (platform === 'android' && m.xcodeBuild !== undefined) ||
        (platform === 'ios' && (typeof m.xcodeBuild !== 'string' || !/^[a-zA-Z0-9]+$/.test(m.xcodeBuild)))) throw new Error();
    const build = join(dir, m.build);
    if (!lstatSync(build).isDirectory()) throw new Error();
    const path = join(build, platform === 'ios' ? 'Products' : 'agent.apk');
    const info = lstatSync(path);
    if (platform === 'ios' ? !info.isDirectory() : !info.isFile()) throw new Error();
    return {path, sha256: m.sha256 as string, xcodeBuild: m.xcodeBuild as string | undefined};
  } catch {
    throw new Error(`9lives: missing or invalid ${platform} driver. Run 9l driver install ${platform}.`);
  }
}
