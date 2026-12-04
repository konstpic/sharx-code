import axios, { type AxiosError } from "axios";
import Qs from "qs";

const api = axios.create({
  withCredentials: true,
});

api.defaults.headers.post["Content-Type"] =
  "application/x-www-form-urlencoded; charset=UTF-8";
api.defaults.headers.common["X-Requested-With"] = "XMLHttpRequest";

api.interceptors.request.use(
  (config) => {
    if (config.data === undefined || config.data === null) {
      return config;
    }
    if (config.data instanceof FormData) {
      if (config.headers) {
        config.headers["Content-Type"] = "multipart/form-data";
      }
    } else if (
      config.headers &&
      config.headers["Content-Type"] === "application/json"
    ) {
      config.data = JSON.stringify(config.data);
    } else {
      config.data = Qs.stringify(config.data, { arrayFormat: "repeat" });
    }
    return config;
  },
  (err) => Promise.reject(err)
);

api.interceptors.response.use(
  (response) => response,
  (error: AxiosError) => {
    if (error.response?.status === 401) {
      if (typeof window !== "undefined") {
        window.location.reload();
      }
    }
    // Surface expected API refusals through the same success/msg contract as other panel actions.
    const response = error.response;
    const refusal = response?.data as { success?: boolean; code?: string } | null;
    if (response?.status === 409 && refusal?.code === "multi_node_disabled") {
      if (typeof window !== "undefined") window.dispatchEvent(new Event("sharx:multi-node-disabled"));
      return Promise.resolve(response);
    }
    if (response?.status === 403 && refusal?.success === false) {
      return Promise.resolve(response);
    }
    return Promise.reject(error);
  }
);

export type Msg<T = unknown> = { success: boolean; msg: string; obj: T };

export async function getJson<T = unknown>(url: string) {
  const { data } = await api.get<Msg<T>>(url);
  return data;
}

export async function postJson<T = unknown>(
  url: string,
  body?: unknown,
  contentTypeJson?: boolean,
  signal?: AbortSignal,
) {
  const { data } = await api.post<Msg<T>>(url, body ?? {}, {
    signal,
    headers: contentTypeJson
      ? { "Content-Type": "application/json" }
      : undefined,
  });
  return data;
}

export { api };
