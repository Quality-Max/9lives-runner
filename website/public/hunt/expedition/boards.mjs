// Each character is one hiding place, in reading order. Capitals are quarry.
export const boards = [
  {
    scenario: 'lilies',
    name: 'Lily leapers',
    noun: 'frogs',
    first: 'frog',
    seconds: 34,
    symbols: 'FfFFffFFf',
    goal: 5,
    title: 'Ripples in the reeds',
    copy: 'Catch five frogs as they leap between the lily pads. The turtles drift along the same banks.',
    real: '🐸',
    fake: '🐢',
    motion: 'hop',
  },
  {
    scenario: 'tide',
    name: 'Against the tide',
    noun: 'salmon',
    first: 'salmon',
    seconds: 31,
    symbols: 'fFFfFfFFF',
    goal: 6,
    title: 'Follow the silver shoal',
    copy: 'Six silver fish swim upstream. Let the striped tropical fish ride the current back to sea.',
    real: '🐟',
    fake: '🐠',
    motion: 'current',
  },
  {
    scenario: 'rail',
    name: 'Last post',
    noun: 'letters',
    first: 'letter',
    seconds: 28,
    symbols: 'FffFFFffF',
    goal: 5,
    title: 'The hillside mail run',
    copy: 'Collect the five numbered letters in postmark order, 1 through 5. Leave the parcels on the train.',
    real: '✉️',
    fake: '📦',
    motion: 'rail',
    ordered: true,
  },
  {
    scenario: 'glasshouse',
    name: 'Night shift',
    noun: 'moths',
    first: 'moth',
    seconds: 25,
    symbols: 'fFFFffFFF',
    goal: 6,
    title: 'Wings under glass',
    copy: 'Six pale moths flutter through the moonlit greenhouse. Watch for their next glow and leave the crickets alone.',
    real: '🦋',
    fake: '🦗',
    motion: 'flutter',
  },
  {
    scenario: 'orbit',
    name: 'Clockwork sky',
    noun: 'moons',
    first: 'moon',
    seconds: 22,
    symbols: 'FFfFFffFF',
    goal: 6,
    title: 'Map the lunar orbits',
    copy: 'Find six crescent moons circling the observatory. Steer clear of the ringed planets. A wrong spot costs two seconds.',
    real: '🌙',
    fake: '🪐',
    motion: 'orbit',
    penalty: 2,
  },
  {
    scenario: 'parade',
    name: 'Lantern relay',
    noun: 'lanterns',
    first: 'lantern',
    seconds: 20,
    symbols: 'FfFFFfFfF',
    goal: 6,
    title: 'Light the river procession',
    copy: 'Follow lanterns 1 through 6 as they rise and sway. Fireworks and out-of-order lanterns cost two seconds.',
    real: '🏮',
    fake: '🎇',
    motion: 'rise',
    ordered: true,
    penalty: 2,
  },
].map((board) => ({
  ...board,
  challenge: true,
  tag: board.name.toUpperCase(),
  hint: board.copy,
  decoy: 'That one is a lookalike.',
}));

export function winningIds(level) {
  const board = boards[level - 7];
  if (board)
    return [...board.symbols].flatMap((symbol, id) =>
      symbol === 'F' ? [id] : [],
    );
  if ([1, 2].includes(level)) return [0, 1, 2, 3, 4, 5, 6, 7, 8];
  if ([3, 5, 6].includes(level)) return [1, 2, 4, 5, 6, 8];
  if (level === 4) return [4];
  return [];
}
