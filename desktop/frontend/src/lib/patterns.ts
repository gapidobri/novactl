const stripes = (angle: number, gap: number) => `repeating-linear-gradient(${angle}deg, #fff 0 2px, #000 2px ${gap}px)`

// Test patterns by their name in internal/nova (TestModeNames).
export const patterns = [
  { id: 'off', name: 'Off', fill: '#26262A' },
  { id: 'red', name: 'Red', fill: '#E0352B' },
  { id: 'green', name: 'Green', fill: '#22B14C' },
  { id: 'blue', name: 'Blue', fill: '#2B54E0' },
  { id: 'white', name: 'White', fill: '#F2F2F2' },
  { id: 'gray', name: 'Grey ramp', fill: 'linear-gradient(90deg, #000, #fff)' },
  { id: 'hlines', name: 'Horizontal lines', fill: stripes(0, 6) },
  { id: 'vlines', name: 'Vertical lines', fill: stripes(90, 6) },
  { id: 'diagonal', name: 'Diagonal lines', fill: stripes(45, 8) },
  { id: 'aging', name: 'Aging', fill: '#B0B0B0' },
]
