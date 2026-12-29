import type { DeploymentMode } from '@/lib/api/model-serving'

// The pods of each mode, as [x, y] of their squares, and the lines between
// them, as [from, to] indexes.
const PICTURES: Record<
  DeploymentMode,
  { pods: [number, number][]; links: [number, number][] }
> = {
  single: { pods: [[2, 18]], links: [] },
  // A leader and the workers that run one model with it.
  multi: {
    pods: [
      [2, 18],
      [44, 2],
      [44, 18],
      [44, 34],
    ],
    links: [
      [0, 1],
      [0, 2],
      [0, 3],
    ],
  },
  // The router, then prefill, then decode.
  pd: {
    pods: [
      [2, 18],
      [40, 6],
      [40, 30],
      [78, 6],
      [78, 30],
    ],
    links: [
      [0, 1],
      [0, 2],
      [1, 3],
      [1, 4],
      [2, 3],
      [2, 4],
    ],
  },
}

const SIZE = 14

// DeploymentModePicture sketches how a mode lays out its pods; the text next
// to it says the same.
export function DeploymentModePicture({ mode }: { mode: DeploymentMode }) {
  const { pods, links } = PICTURES[mode]
  const center = ([x, y]: [number, number]) => [x + SIZE / 2, y + SIZE / 2]

  return (
    <svg
      viewBox="0 0 94 50"
      className="mb-2 h-[50px] w-[94px] fill-current stroke-current"
      aria-hidden
    >
      {links.map(([from, to]) => {
        const [x1, y1] = center(pods[from])
        const [x2, y2] = center(pods[to])
        return (
          <line
            key={`${from}-${to}`}
            x1={x1}
            y1={y1}
            x2={x2}
            y2={y2}
            strokeWidth={1.5}
            opacity={0.35}
          />
        )
      })}
      {pods.map(([x, y]) => (
        <rect
          key={`${x}-${y}`}
          x={x}
          y={y}
          width={SIZE}
          height={SIZE}
          rx={4}
          stroke="none"
        />
      ))}
    </svg>
  )
}
