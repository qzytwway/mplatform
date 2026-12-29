import { cn } from '@/lib/utils'

// A node with more GPUs than this, as vGPU nodes have, is drawn as one bar.
const MAX_CELLS = 16

interface GPUCellsProps {
  // What the node's GPUs are used for, in drawing order.
  parts: { key: string; count: number; color: string }[]
  // Says in words what the cells show.
  label: string
}

// GPUCells draws a node's GPUs as one square each.
export function GPUCells({ parts, label }: GPUCellsProps) {
  const total = parts.reduce((sum, part) => sum + part.count, 0)

  if (total > MAX_CELLS)
    return (
      <div role="img" aria-label={label} className="flex h-3 gap-0.5">
        {parts.map(({ key, count, color }) => (
          <span
            key={key}
            className={cn('rounded-sm', color, count === 0 && 'hidden')}
            style={{ flexGrow: count }}
          />
        ))}
      </div>
    )
  return (
    <div role="img" aria-label={label} className="flex flex-wrap gap-1.5">
      {parts.flatMap(({ key, count, color }) =>
        Array.from({ length: count }, (_, index) => (
          <span
            key={`${key}-${index}`}
            className={cn('size-6 rounded-md', color)}
          />
        ))
      )}
    </div>
  )
}
