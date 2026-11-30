import type { AxiosPromise } from "axios";
import request from "@/utils/request";

export interface SubscriptionSource {
  id: number;
  name: string;
  host: string;
  status: "ready" | "stale" | "unavailable" | "denied";
  nodeCount: number;
  lastSuccessAt: number;
}

export function listSubscriptionSources(
  accountId: number
): AxiosPromise<SubscriptionSource[]> {
  return request.get(`/account/${accountId}/subscriptionSources`);
}

export function saveSubscriptionSource(
  accountId: number,
  sourceId: number | undefined,
  data: { name: string; url: string }
): AxiosPromise<SubscriptionSource> {
  const path = `/account/${accountId}/subscriptionSources`;
  return sourceId === undefined
    ? request.post(path, data)
    : request.put(`${path}/${sourceId}`, data);
}

export function refreshSubscriptionSource(
  accountId: number,
  sourceId: number
): AxiosPromise<SubscriptionSource> {
  return request.post(
    `/account/${accountId}/subscriptionSources/${sourceId}/refresh`
  );
}

export function deleteSubscriptionSource(
  accountId: number,
  sourceId: number
): AxiosPromise {
  return request.delete(
    `/account/${accountId}/subscriptionSources/${sourceId}`
  );
}
