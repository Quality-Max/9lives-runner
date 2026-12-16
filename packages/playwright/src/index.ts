import {test as base, expect} from '@playwright/test';
import {engineIdentity} from './protocol';
import {executeGoal, type GoalOptions, type GoalResult} from './goal';
import {browserTest} from './origins';
export type {GoalOptions, GoalResult} from './goal';

export type NineLives = {
  /** Execute a named step; assertions and browser handles remain ordinary Playwright. */
  goal(instruction: string, options?: GoalOptions): Promise<GoalResult>;
  step<T>(name: string, body: () => Promise<T>): Promise<T>;
};

export const test = browserTest.extend<{n9l: NineLives}>({
  n9l: async ({page}, use, testInfo) => {
    engineIdentity();
    await use({goal: (instruction, options) => base.step('9l goal', () => {
      if (testInfo.retry > 0) throw new Error('9lives goal stopped: automatic goal retries disabled');
      return executeGoal(page, instruction, options);
    }), step: (name, body) => base.step(name, body)});
  },
});
export {expect};
export {protocolVersion} from './protocol';
export {createTargetTest, TargetApp, webTargetDriver, targetCapabilities, TargetSetupError, validTargetSetup, validTargetDiagnostic, failureCaptureLimits, failureCaptureAttachments, validTargetLayer, classifyLayer, failureLayers, layerEvidence} from './targets';
export type {TargetDriver, TargetHandle, ControlState, TargetIdentity, TargetContext, TargetState, TargetFixtures, TargetOperation, TargetOperationOptions, TargetSetupRecord, SetupClassification, TargetDiagnostic, WindowObservation, TargetLayer, TargetLayerEvidence, FailureLayer, TargetPoint, TargetRect, TargetSize, ScrollDirection, TargetFailureCapture} from './targets';
export type {DeviceOptions, DeviceEvent} from './device-batch';
