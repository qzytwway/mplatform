import { getResourceSingular } from '@/lib/resource-metadata'

export function toSingularResource(resource: string) {
  return getResourceSingular(resource) || resource.toLowerCase()
}

export function buildInputDefaults(
  inputRequest:
    | {
        fields?: Array<{
          name: string
          type: 'text' | 'number' | 'textarea' | 'select' | 'switch'
          defaultValue?: string
        }>
      }
    | undefined
): Record<string, string | boolean> {
  const values: Record<string, string | boolean> = {}
  for (const field of inputRequest?.fields || []) {
    if (field.type === 'switch') {
      values[field.name] = field.defaultValue === 'true'
      continue
    }
    values[field.name] = field.defaultValue || ''
  }
  return values
}
