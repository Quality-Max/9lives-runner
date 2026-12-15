// Audited against public/research/react-native-typescript.csv in research.test.tsx.
export const scheduled = 16;
export const results = [
  {
    "tool": "9lives",
    "passed": 13,
    "median": 7.1854,
    "p90": 8.2545,
    "first": 8.2545,
    "later": 7.1139,
    "a": 7.5487,
    "b": 7.1854,
    "suite": 54.071
  },
  {
    "tool": "Appium + WebdriverIO",
    "passed": 16,
    "median": 11.9395,
    "p90": 14.5635,
    "first": 14.4648,
    "later": 11.5619,
    "a": 12.4279,
    "b": 11.9395,
    "suite": 82.88
  }
] as const;
export const pairs = [
  [1, 1, "A", 8.2545, 13.7705],
  [1, 2, "B", 7.0266, 11.5619],
  [1, 3, "B", 7.2137, 11.7342],
  [1, 4, "A", 5.8672, 11.0052],
  [3, 1, "A", 8.1831, 14.4648],
  [3, 2, "B", 7.5101, 11.2159],
  [3, 3, "B", 7.1571, 12.1447],
  [3, 4, "A", 5.5225, 17.7633],
  [4, 1, "B", 9.264, 14.5635],
  [4, 2, "A", 7.1139, 11.0853],
  [4, 3, "A", 7.9835, 10.2689],
  [4, 4, "B", 5.9065, 12.5268],
] as const;
export const wins = pairs.filter(([, , , a, b]) => a < b).length;
