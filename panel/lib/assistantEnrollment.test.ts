import { afterEach, expect, it, vi } from "vitest";
import { nodeEnrollmentFields, openNodeEnrollment, takeNodeEnrollment } from "./assistantEnrollment";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it("preserves the operator's scheme, explicit port, and IPv6 brackets", () => {
  expect(nodeEnrollmentFields({name:"Lab",address:"https://[fd00::1]:443"})).toEqual({name:"Lab",host:"[fd00::1]",port:"443",useTls:true});
  expect(nodeEnrollmentFields({address:"http://worker.test:80"})).toEqual({name:"",host:"worker.test",port:"80",useTls:false});
  for (const address of ["https://worker.test", "https://user:pass@worker.test:443", "http://worker:8000/x", "http://worker:65536"]) {
    expect(nodeEnrollmentFields({address})).toEqual({name:""});
  }
});

it("opens only the native page and passes a single-use draft scoped to the operator and panel", () => {
  vi.useFakeTimers();
  const storage = new Map<string,string>();
  vi.stubGlobal("sessionStorage", {
    setItem:(k:string,v:string) => storage.set(k,v),
    getItem:(k:string) => storage.get(k) ?? null,
    removeItem:(k:string) => storage.delete(k),
  });
  const location = { pathname:"/private/panel/clients/", assign:vi.fn() };
  vi.stubGlobal("window", { __SHARX_BASE_PATH__:"/private", location, dispatchEvent:vi.fn() });
  const draft = {name:"Lab",address:"http://worker.test:8080"};
  openNodeEnrollment(7, draft);
  expect(location.assign).toHaveBeenCalledWith("/private/panel/nodes/");
  expect(takeNodeEnrollment(8)).toBeNull();
  expect(takeNodeEnrollment(7)).toEqual(draft);
  expect(takeNodeEnrollment(7)).toBeNull();
  openNodeEnrollment(7, draft);
  vi.advanceTimersByTime(31000);
  expect(takeNodeEnrollment(7)).toBeNull();
});
