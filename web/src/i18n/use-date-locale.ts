"use client";

import { enUS } from "date-fns/locale/en-US";

import { useLiveTranslation } from "./use-live-translation";

export function useDateLocale() {
  const { locale } = useLiveTranslation();
  return {
    locale,
    dateLocale: enUS,
    datePattern: "MMM d, yyyy",
  };
}
