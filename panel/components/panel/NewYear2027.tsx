"use client";

import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Sparkles } from "lucide-react";
import { api, type Msg } from "@/lib/api";
import { panel } from "@/lib/paths";
import { milestones, highlights } from "@/lib/yearMilestones";
import {
  releaseDates,
  published,
  type PublishedVersion,
} from "@/lib/yearReleases";
import { Button, Modal } from "@/components/ui";
import { LoginWaves } from "../login/LoginWaves";
import css from "./NewYear2027.module.css";

export default function NewYear2027() {
  const [open, setOpen] = useState(false);
  const [section, select] = useState(0);
  const { i18n } = useTranslation();
  const ru = i18n.language.startsWith("ru");
  useEffect(() => {
    // Wait for the user to finish any first-run choice or help dialogue.
    // The server checks its calendar and atomically grants only one tab the greeting.
    const ctrl = new AbortController();
    let timer: number;
    function ready() {
      return (
        !document.hidden &&
        !document.querySelector(
          '[role="dialog"],[role="alertdialog"],dialog[open],[data-dashboard-choice-pending]',
        )
      );
    }
    function schedule(granted: boolean) {
      timer = window.setTimeout(
        async () => {
          if (!ready()) {
            schedule(granted);
            return;
          }
          if (granted) {
            setOpen(true);
            return;
          }
          try {
            const response = await api.post<Msg<{ show: boolean }>>(
              panel("setting/newYear2027"),
              undefined,
              { signal: ctrl.signal, timeout: 8000 },
            );
            if (
              !ctrl.signal.aborted &&
              response.data?.success &&
              response.data.obj?.show === true
            ) {
              if (ready()) setOpen(true);
              else schedule(true);
            }
          } catch {
            /* An optional greeting never interrupts login. */
          }
        },
        granted ? 600 : 1400,
      );
    }
    schedule(false);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  }, []);
  if (!open) return null;
  const close = () => setOpen(false);
  const date = new Intl.DateTimeFormat(ru ? "ru-RU" : "en-GB", {
    day: "numeric",
    month: "short",
    timeZone: "UTC",
  });
  const titles = ru
    ? ["Главное", "v1.x", "v2.0 – 2.12", "v2.13 – 2.18", "Архив"]
    : ["Highlights", "v1.x", "v2.0 – 2.12", "v2.13 – 2.18", "Archive"];
  const rows = section === 0 ? highlights : (milestones[section - 1] ?? []);
  const shortDate = (v: PublishedVersion) =>
    date.format(new Date(releaseDates[v]));
  const month = new Intl.DateTimeFormat(ru ? "ru-RU" : "en-GB", {
    month: "long",
    timeZone: "UTC",
  });
  return (
    <Modal
      open
      onClose={close}
      width={745}
      assistantManual
      bodyClassName="!p-0"
      title={
        <span className={css.title}>
          <Sparkles size={18} />
          SharX · {ru ? "Итоги года" : "Year in review"}
        </span>
      }
      footer={
        <div className={css.end}>
          <span>
            {ru ? "konstpic, автор SharX" : "konstpic, creator of SharX"}
          </span>
          <Button autoFocus variant="primary" onClick={close}>
            {ru ? "С Новым годом!" : "Happy New Year!"}
          </Button>
        </div>
      }
    >
      <div className={css.banner}>
        <LoginWaves />
        <h2>
          {ru ? "С Новым годом!" : "Happy New Year!"}
          <strong>2027</strong>
        </h2>
      </div>
      <div className={css.body}>
        <p>
          {ru
            ? "Спасибо, что пользуетесь SharX, делитесь идеями и поддерживаете меня как автора. Благодаря вам я могу развивать проект дальше."
            : "Thank you for using SharX, sharing ideas and supporting me as its creator. You make it possible for me to keep developing the project."}
        </p>
        <p>
          {ru
            ? "В 2027 году продолжу делать панель удобнее и надёжнее. Пусть в новом году будет больше времени на близких, а все ноды будут в сети!"
            : "In 2027, I’ll keep making the panel easier to use and more reliable. I hope the new year brings more time with your loved ones and keeps all your nodes online!"}
        </p>
        <div className={css.timeline}>
          <h3>{ru ? "Как вырос SharX" : "How SharX grew"}</h3>
          <div
            className={css.sections}
            role="group"
            aria-label={ru ? "Период" : "Period"}
          >
            {titles.map((title, i) => (
              <button
                type="button"
                key={title}
                aria-pressed={section === i}
                onClick={() => select(i)}
              >
                {title}
              </button>
            ))}
          </div>
        </div>
        {section === 4 ? (
          <div className={css.archive}>
            <p>
              {ru
                ? "Стабильные релизы с v1.0.0 по v2.17.9"
                : "Stable releases from v1.0.0 to v2.17.9"}{" "}
              · {published.length}
            </p>
            {Array.from(
              new Set(published.map((v) => releaseDates[v].slice(0, 7))),
            ).map((key) => (
              <section key={key}>
                <h4>{month.format(new Date(key + "-01"))}</h4>
                <div>
                  {published
                    .filter((v) => releaseDates[v].startsWith(key))
                    .map((v) => (
                      <a
                        key={v}
                        title={shortDate(v)}
                        href={
                          "https://github.com/konstpic/SharX/releases/tag/" + v
                        }
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        {v}
                      </a>
                    ))}
                </div>
              </section>
            ))}
          </div>
        ) : (
          <ol>
            {rows.map((m) => (
              <li key={m.version}>
                {m.version === "v2.18.0" ? (
                  <>
                    <span>{ru ? "Сейчас" : "Now"}</span>
                    <b>{m.version}</b>
                  </>
                ) : (
                  <>
                    <time dateTime={releaseDates[m.version]}>
                      {shortDate(m.version)}
                    </time>
                    <a
                      href={
                        "https://github.com/konstpic/SharX/releases/tag/" +
                        m.version
                      }
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      {m.version}
                    </a>
                  </>
                )}
                <span>{ru ? m.ru : m.en}</span>
              </li>
            ))}
          </ol>
        )}
      </div>
    </Modal>
  );
}
