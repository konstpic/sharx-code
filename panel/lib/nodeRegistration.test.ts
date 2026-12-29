import { beforeEach, expect, it, vi } from "vitest";
import { postJson } from "@/lib/api";
import { verifyRegisteredNode } from "./nodeRegistration";
import { panel } from "./paths";

vi.mock("@/lib/api", () => ({ getJson: vi.fn(), postJson: vi.fn() }));

const post = vi.mocked(postJson);
const busy = { response: { status: 429, headers: { "retry-after": "13" }, data: { msg: "busy" } } };
beforeEach(() => { post.mockReset(); });

it("honors Retry-After and retries only the saved node's check", async () => {
  const wait = vi.fn(async () => {});
  post.mockRejectedValueOnce(busy).mockResolvedValueOnce({ success: true, msg: "", obj: null });
  const result = await verifyRegisteredNode(17, wait);
  expect(result.success).toBe(true);
  expect(wait).toHaveBeenCalledExactlyOnceWith(13000);
  expect(post.mock.calls.map(([url]) => url)).toEqual([panel("node/check/17"), panel("node/check/17")]);
});

it("preserves the verification step on repeated throttling and connection failures", async () => {
  const wait = vi.fn(async () => {});
  post.mockRejectedValueOnce(busy).mockRejectedValueOnce(busy).mockRejectedValueOnce(new Error("network"));
  expect(await verifyRegisteredNode(23, wait)).toEqual({ success: false, msg: "busy" });
  expect((await verifyRegisteredNode(23, wait)).success).toBe(false);
  expect(wait).toHaveBeenCalledOnce();
  expect(post.mock.calls.map(([url]) => url)).toEqual(Array(3).fill(panel("node/check/23")));
});
