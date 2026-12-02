import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'

interface SectionProps {
  title: string
  hint?: string
  link?: { to: string; label: string }
  // Buttons that act on the section, at the right of its header.
  actions?: ReactNode
  children: ReactNode
}

// A header row over a rule, then content, with no box around it.
export function Section({
  title,
  hint,
  link,
  actions,
  children,
}: SectionProps) {
  return (
    <section className="flex min-w-0 flex-col">
      <header className="flex flex-wrap items-baseline gap-x-3 gap-y-1 border-b py-2">
        <h2 className="text-sm font-semibold">{title}</h2>
        {hint && <span className="text-xs text-muted-foreground">{hint}</span>}
        {link && (
          <Link to={link.to} className="ml-auto text-xs app-link">
            {link.label}
          </Link>
        )}
        {actions && (
          <div className="ml-auto flex shrink-0 items-center gap-2 self-center">
            {actions}
          </div>
        )}
      </header>
      <div className="min-w-0 flex-1 pt-3">{children}</div>
    </section>
  )
}
