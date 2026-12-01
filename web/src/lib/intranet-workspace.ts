export interface WorkspaceTask {
  id: string;
  created_at: string;
  created_unix?: number;
}

// The tasks endpoint is pin-sorted. Pick the latest creation explicitly rather
// than silently treating a pinned historical task as the newest engagement.
export function latestWorkspaceTask<T extends WorkspaceTask>(tasks: readonly T[]): T | undefined {
  return [...tasks].sort((left, right) => {
    const leftTime = left.created_unix ?? Date.parse(left.created_at) / 1000;
    const rightTime = right.created_unix ?? Date.parse(right.created_at) / 1000;
    const delta = (Number.isFinite(rightTime) ? rightTime : 0) - (Number.isFinite(leftTime) ? leftTime : 0);
    return delta || Number(right.id) - Number(left.id) || right.id.localeCompare(left.id);
  })[0];
}

export function resolveWorkspaceTask<T extends WorkspaceTask>(tasks: readonly T[], requestedID: string): T | undefined {
  return requestedID ? tasks.find((task) => task.id === requestedID) : latestWorkspaceTask(tasks);
}
