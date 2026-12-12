import {spawn, type ChildProcess} from 'node:child_process';
import {connectDeviceAgent} from './device-agent';
import type {TargetContext} from './targets';

export async function connectIOSAgent(socket: string, plan: string, derived: string,
    udid: string, bundleId: string, env: NodeJS.ProcessEnv, c: TargetContext,
    own: (process: ChildProcess) => void) {
  return connectDeviceAgent(socket, udid, bundleId, c, () => {
    const child = spawn('/usr/bin/xcodebuild', ['test-without-building', '-xctestrun', plan,
      '-destination', `platform=iOS Simulator,id=${udid}`, '-derivedDataPath', derived,
      '-parallel-testing-enabled', 'NO', '-collect-test-diagnostics', 'never'],
      {env, cwd: derived, stdio: 'ignore', detached: true});
    own(child);
    return child;
  });
}
