const WIDTH = 100
const HEIGHT = 48
// Keeps the line's own width inside the box.
const PADDING = 2

interface ThroughputSparklineProps {
  points: [number, number][]
  // The period drawn, in seconds like the times of the points.
  start: number
  end: number
  step: number
  label: string
}

// ThroughputSparkline draws how one service's throughput moved, on a scale of
// its own that starts at zero. Periods without data stay empty.
export function ThroughputSparkline({
  points,
  start,
  end,
  step,
  label,
}: ThroughputSparklineProps) {
  const bottom = HEIGHT - PADDING
  // An idle service has no highest value to scale by.
  const max = Math.max(...points.map(([, value]) => value)) || 1
  const x = (time: number) =>
    Number((((time - start) / (end - start)) * WIDTH).toFixed(2))
  const y = (value: number) =>
    Number((bottom - (value / max) * (bottom - PADDING)).toFixed(2))

  const runs: [number, number][][] = []
  points.forEach((point, index) => {
    if (index === 0 || point[0] - points[index - 1][0] > step * 1.5)
      runs.push([])
    runs[runs.length - 1].push(point)
  })

  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
      preserveAspectRatio="none"
      className="h-12 w-full text-chart-1"
    >
      {runs.map((run) => {
        const path = run
          .map(([time, value], i) => `${i ? 'L' : 'M'}${x(time)} ${y(value)}`)
          .join(' ')
        const first = x(run[0][0])
        const last = x(run[run.length - 1][0])
        return (
          <g key={run[0][0]}>
            <path
              d={`${path} L${last} ${HEIGHT} L${first} ${HEIGHT} Z`}
              fill="currentColor"
              fillOpacity={0.12}
            />
            <path
              data-line
              // A round cap turns a line of no length into a dot.
              d={run.length === 1 ? `${path} h0` : path}
              fill="none"
              stroke="currentColor"
              strokeWidth={2}
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          </g>
        )
      })}
    </svg>
  )
}
