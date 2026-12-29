import type { ReactNode } from 'react'

// SoftPanel groups fields by its surface alone: no border, shadow or rule. The
// page around it carries data-soft-ground, and styles/base.css fills the
// fields inside.
export function SoftPanel({
  title,
  children,
}: {
  title: string
  children: ReactNode
}) {
  return (
    <section
      data-soft-panel
      className="flex flex-col gap-5 rounded-2xl bg-card p-6"
    >
      <h2 className="text-base font-semibold">{title}</h2>
      {children}
    </section>
  )
}
