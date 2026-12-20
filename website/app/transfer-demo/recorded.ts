import { results } from '../transfer-example';
import evidence from './runs.json';

const platforms = {
  'web:finance': 'Chromium',
  'android:finance': 'Android API 35 emulator',
  'ios:finance': 'iOS 27.0 Simulator',
};

function recorded(target: string, build: 'healthy' | 'defect') {
  const matches = evidence.runs.filter(run => run.target === target && run.build === build);
  if (matches.length !== 1 || !matches[0].validated || matches[0].executedTests !== 1) {
    throw new Error('Expected one validated transfer per target and build');
  }
  return matches[0];
}

export const rows = results.map(example => ({
  ...example, platform: platforms[example.target],
  healthy: recorded(example.target, 'healthy'),
  defect: recorded(example.target, 'defect'),
}));
