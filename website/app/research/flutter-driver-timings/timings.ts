// Successful medians in seconds. The tests recompute these from the downloadable attempts.
export type Result = { passed: number, steps: number | null, command: number | null };
type Comparison = { os: string, flow: string, prototype: Result, appium: Result };
export const comparisons: Comparison[] = [
  { os: 'Android', flow: 'Login & onboarding', prototype: { passed: 5, steps: 13.342, command: 46.2 }, appium: { passed: 5, steps: 26.967, command: 32.7 } },
  { os: 'Android', flow: 'Activation', prototype: { passed: 5, steps: 21.675, command: 55.2 }, appium: { passed: 5, steps: 52.478, command: 57.6 } },
  { os: 'Android', flow: 'Deep link', prototype: { passed: 4, steps: 8.2935, command: 42.0 }, appium: { passed: 5, steps: 10.798, command: 16.0 } },
  { os: 'Android', flow: 'Save & sign out', prototype: { passed: 4, steps: 28.612, command: 63.2 }, appium: { passed: 5, steps: 67.259, command: 74.2 } },
  { os: 'Android', flow: 'Password reset', prototype: { passed: 5, steps: 20.738, command: 54.1 }, appium: { passed: 5, steps: 39.167, command: 44.8 } },
  { os: 'Android', flow: 'WebSocket recovery', prototype: { passed: 4, steps: 41.7485, command: 75.35 }, appium: { passed: 5, steps: 74.235, command: 79.7 } },
  { os: 'iOS', flow: 'Login & onboarding', prototype: { passed: 5, steps: 20.671, command: 54.4 }, appium: { passed: 5, steps: 31.822, command: 36.5 } },
  { os: 'iOS', flow: 'Activation', prototype: { passed: 5, steps: 48.004, command: 81.6 }, appium: { passed: 5, steps: 65.569, command: 69.9 } },
  { os: 'iOS', flow: 'Deep link', prototype: { passed: 5, steps: 8.852, command: 42.0 }, appium: { passed: 5, steps: 12.35, command: 16.8 } },
  { os: 'iOS', flow: 'Save & sign out', prototype: { passed: 5, steps: 55.363, command: 89.0 }, appium: { passed: 0, steps: null, command: null } },
  { os: 'iOS', flow: 'Password reset', prototype: { passed: 5, steps: 30.829, command: 65.5 }, appium: { passed: 5, steps: 46.311, command: 51.2 } },
  { os: 'iOS', flow: 'WebSocket recovery', prototype: { passed: 5, steps: 52.109, command: 85.6 }, appium: { passed: 5, steps: 74.154, command: 79.0 } },
];
