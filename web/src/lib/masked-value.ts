// The marker is a write-back instruction to preserve a stored value. It must
// stay in form state, but never appear as the editable value shown to a user.
export function isMaskedValue(value: string): boolean {
  return value.trim().startsWith("__masked__");
}
