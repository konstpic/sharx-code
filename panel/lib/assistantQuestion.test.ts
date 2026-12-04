import { expect, it } from "vitest";
import { assistantQuestion, pendingAssistantQuestion } from "./assistantQuestion";

it("binds a reply to the pending server question and leaves completed requests alone", () => {
  const question = { id:"q1", field:"port", label:"Какой порт?" };
  expect(assistantQuestion({ text:"Укажите порт", question })).toBe(question);
  expect(pendingAssistantQuestion([{role:"assistant",content:"Укажите порт",question}])).toBe(question);
  expect(pendingAssistantQuestion([{role:"assistant",content:"Укажите порт",question}, {role:"user", content:"8443"}])).toBeUndefined();
});

it("recognizes plain text questions without turning a report or navigation into a question", () => {
  expect(assistantQuestion({text:"Какой порт использовать?"})).toEqual({label:"Какой порт использовать?"});
  expect(assistantQuestion({text:"Ноды?",inventory:[]})).toBeUndefined();
  expect(assistantQuestion({text:"See the wizard?",page:"nodes"})).toBeUndefined();
  expect(assistantQuestion({text:"Применено."})).toBeUndefined();
});
