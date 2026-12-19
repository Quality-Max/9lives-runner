// Display values from docs/benchmarks/2026-12-19/maestro-timing.json.
export const timing = {
  "android": {
    "pairs": 20,
    "completed": {
      "9lives": 19,
      "Maestro": 20
    },
    "completePairs": 19,
    "coldRunSeconds": {
      "9lives": {
        "median": 23.94,
        "p90": 25.01
      },
      "Maestro": {
        "median": 42.56,
        "p90": 44.56
      }
    },
    "inAppSeconds": {
      "9lives": {
        "median": 1.37,
        "p90": 1.59
      },
      "Maestro": {
        "median": 14.16,
        "p90": 15.42
      }
    }
  },
  "ios": {
    "pairs": 20,
    "completed": {
      "9lives": 20,
      "Maestro": 20
    },
    "completePairs": 20,
    "coldRunSeconds": {
      "9lives": {
        "median": 34.37,
        "p90": 35.68
      },
      "Maestro": {
        "median": 41.6,
        "p90": 42.49
      }
    },
    "inAppSeconds": {
      "9lives": {
        "median": 4.34,
        "p90": 4.41
      },
      "Maestro": {
        "median": 4.16,
        "p90": 4.3
      }
    }
  }
} as const;
