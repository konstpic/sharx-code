// The server stores one complete dashboard workspace. Start a new write only
// after the previous one settles, and only acknowledge the latest edit.
export function createDashboardLayoutSave<T>(
  save: (snapshot: T) => Promise<boolean>,
  complete: (snapshot: T, ok: boolean) => void,
) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let latest: { snapshot: T } | undefined;
  let running = false;

  function cancel() {
    clearTimeout(timer);
    timer = undefined;
    latest = undefined;
  }

  function schedule(snapshot: T) {
    cancel();
    latest = { snapshot };
    timer = setTimeout(flush, 500);
  }

  async function flush() {
    clearTimeout(timer);
    timer = undefined;
    if (running || !latest) return;
    const job = latest;
    running = true;
    let ok = false;
    try {
      ok = await save(job.snapshot);
    } catch {
      // Keep the draft available for a manual retry.
    }
    running = false;
    if (job === latest) {
      latest = undefined;
      complete(job.snapshot, ok);
    } else if (latest && timer === undefined) {
      // The debounce expired (or Done was clicked) during the last write.
      void flush();
    }
  }

  return { schedule, flush, cancel };
}
