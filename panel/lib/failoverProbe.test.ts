import { expect, it } from "vitest";
import { probePatch } from "./failoverProbe";

const current = { destination: "https://probe.example.org/204", interval: "", timeout: "8s" };

it("leaves defaults and values edited by another administrator untouched", () => {
  expect(probePatch(current, current)).toEqual({});
  expect(probePatch(current, { ...current, interval: " ", timeout: " 5s " })).toEqual({ timeout: "5s" });
});

it("resets just the cleared fields", () => {
  expect(probePatch(current, { ...current, destination: "", timeout: " " })).toEqual({ destination: "", timeout: "" });
});
