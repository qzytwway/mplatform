interface EmptyStateProps {
  title: string
  hint?: string
}

// What a list shows when it has nothing: one line, or a line and what to do
// about it.
export function EmptyState({ title, hint }: EmptyStateProps) {
  return (
    <div className="py-10 text-center text-sm text-muted-foreground">
      <p className={hint ? 'font-medium text-foreground' : undefined}>
        {title}
      </p>
      {hint && <p className="mt-1">{hint}</p>}
    </div>
  )
}
