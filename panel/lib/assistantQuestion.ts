export type AssistantQuestion = { id?: string; field?: string; label: string };
type Reply = {
  text: string;
  question?: AssistantQuestion;
  page?: string;
  plan?: unknown;
  inventory?: unknown;
  control?: number;
  theme?: string;
  find?: string;
};

export function assistantQuestion(reply: Reply): AssistantQuestion | undefined {
  if (reply.question?.label?.trim()) return reply.question;
  if (reply.page || reply.plan || reply.inventory || reply.control || reply.theme || reply.find) return;
  const text = reply.text.trim();
  // Older providers sometimes return the clarification as ordinary text.
  if (
    /[?？][»”"'’)]*$/.test(text) ||
    /^(?:как(?:ой|ое|ую|ие)|куда|which|what)\s[^?？]*[?？]/i.test(text) ||
    /^(?:уточните|назовите|укажите)\s+(?:имя|дату|адрес|порт|название|объект|протокол)/i.test(text)
  ) return { label: text };
}

type ChatLine = { role: string; content: string; question?: AssistantQuestion; page?: string; inventory?: unknown };
export function pendingAssistantQuestion(lines: ChatLine[]) {
  const last = lines.at(-1);
  if (last?.role !== "assistant") return;
  return assistantQuestion({ ...last, text: last.content });
}
