// Limits for the handoff's deployment controls. Image tags and chart versions differ.
export const maxReplicas = 16
export const maxTagLength = 48

export function validImageTag(tag: string) {
  return tag.length <= maxTagLength && /^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$/.test(tag)
}
