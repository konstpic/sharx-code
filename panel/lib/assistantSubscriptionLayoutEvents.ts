export type SubscriptionTextRequest = {
  value: string;
  accept: (apply: () => Promise<void>) => void;
};
export const subscriptionTextEvent = "sharx:assistant-subscription-text";
