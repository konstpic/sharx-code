import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createDashboardLayoutSave } from "./dashboardLayoutSave";

function setup() {
  const writes: string[] = [];
  const completed = vi.fn();
  const replies: ((ok: boolean) => void)[] = [];
  const writer = createDashboardLayoutSave<string>((value) => {
    writes.push(value);
    return new Promise<boolean>((resolve) => replies.push(resolve));
  }, completed);
  return { writer, writes, completed, replies };
}

describe("dashboard layout persistence", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("writes the edited workspace once when Done flushes a pending autosave", async () => {
    const { writer, writes, completed, replies } = setup();
    writer.schedule("A");
    await vi.advanceTimersByTimeAsync(450);
    writer.schedule("B");
    const save = writer.flush();
    void writer.flush();
    expect(writes).toEqual(["B"]);
    replies[0](true);
    await save;
    await vi.advanceTimersByTimeAsync(500);
    expect(writes).toEqual(["B"]);
    expect(completed.mock.calls).toEqual([["B", true]]);
  });

  it("does not unlock monitoring when an earlier write finishes before the next debounce", async () => {
    const { writer, writes, completed, replies } = setup();
    writer.schedule("A");
    const first = writer.flush();
    writer.cancel();
    writer.schedule("B");
    replies[0](true);
    await first;
    expect(completed).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(499);
    expect(writes).toEqual(["A"]);
    await vi.advanceTimersByTimeAsync(1);
    expect(writes).toEqual(["A", "B"]);
    replies[1](true);
    await Promise.resolve();
    expect(completed.mock.calls).toEqual([["B", true]]);
  });

  it("serializes slow writes and sends the newest pending edit even if the previous one failed", async () => {
    const { writer, writes, completed, replies } = setup();
    writer.schedule("A");
    await vi.advanceTimersByTimeAsync(500);
    writer.schedule("B");
    await vi.advanceTimersByTimeAsync(510);
    writer.schedule("C");
    void writer.flush();
    expect(writes).toEqual(["A"]);
    replies[0](false);
    await Promise.resolve();
    expect(writes).toEqual(["A", "C"]);
    expect(completed).not.toHaveBeenCalled();
    replies[1](true);
    await Promise.resolve();
    expect(completed.mock.calls).toEqual([["C", true]]);
  });

  it("lets a failed save retry the same draft without editing it again", async () => {
    const save = vi
      .fn<() => Promise<boolean>>()
      .mockResolvedValueOnce(false)
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce(true);
    const complete = vi.fn();
    const writer = createDashboardLayoutSave<string>(save, complete);
    for (let i = 0; i < 3; i++) {
      writer.schedule("draft");
      await vi.advanceTimersByTimeAsync(500);
    }
    expect(complete.mock.calls).toEqual([
      ["draft", false],
      ["draft", false],
      ["draft", true],
    ]);
  });

  it("ignores callbacks and deferred edits after the builder unmounts", async () => {
    const { writer, writes, completed, replies } = setup();
    writer.schedule("A");
    const save = writer.flush();
    writer.schedule("B");
    writer.cancel();
    replies[0](true);
    await save;
    await vi.advanceTimersByTimeAsync(500);
    expect(writes).toEqual(["A"]);
    expect(completed).not.toHaveBeenCalled();
  });
});
