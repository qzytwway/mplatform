import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'

interface SoftPanelProps {
  title: string
  hint?: string
  link?: { to: string; label: string }
  children: ReactNode
}

// SoftPanel groups fields by its surface alone: no border, shadow or rule. The
// page around it carries data-soft-ground, and styles/base.css fills the
// fields inside.
export function SoftPanel({ title, hint, link, children }: SoftPanelProps) {
  return (
    <section
      data-soft-panel
      className="flex min-w-0 flex-col gap-5 rounded-2xl bg-card p-6"
    >
      <header className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h2 className="text-base font-semibold">{title}</h2>
        {hint && <span className="text-xs text-muted-foreground">{hint}</span>}
        {link && (
          <Link to={link.to} className="ml-auto text-sm app-link">
            {link.label}
          </Link>
        )}
      </header>
      {children}
    </section>
  )
}
