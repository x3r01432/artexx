"use client";

import * as React from "react";

import Link from "next/link";

import { ArrowUpCircleIcon } from "lucide-react";
import { useTranslation } from "react-i18next";

import { api } from "@/lib/api";

/**
 * "New version available" prompt in the top bar: Check once when the entire page is loaded. If there is an update, it will be highlighted next to the version number.
 * Click the "Version and Updates" card to go directly to the system configuration page.
 *
 * The backend caches GitHub query results for 30 minutes, so it is safe to check it every time it is mounted.
 * ——The unauthenticated GitHub API only has 60 times/hour/IP. If there is no such layer of caching, open a few more tabs.
 * will use up the quota, and then I really want to update but I can't find it.
 *
 * Silence when query fails: The top bar is not the place to report errors. Users can see the reasons by going to the settings page and clicking "Check for Updates".
 */
export function UpdateBadge() {
  const { t } = useTranslation();
  const [latest, setLatest] = React.useState("");

  React.useEffect(() => {
    let alive = true;
    api
      .checkUpdate()
      .then((r) => {
        // has_update already includes the judgment of "comparable version numbers", and this prompt will not be displayed during development builds.
        if (alive && r.has_update && r.latest) setLatest(r.latest.replace(/^v(?=\d)/, ""));
      })
      .catch(() => {
        // Silent: There should be no error in the top bar even if there is no Internet connection/GitHub current limit.
      });
    return () => {
      alive = false;
    };
  }, []);

  if (!latest) return null;

  return (
    <Link
      href="/system/settings"
      title={t("update.hint", { version: latest })}
      className="inline-flex items-center gap-1.5 rounded-full bg-primary px-2.5 py-1 font-medium text-primary-foreground text-xs transition-opacity hover:opacity-90"
    >
      {/* Breathing point: There are many elements in the top bar. Pure text is easy to be ignored, but animation makes it visible at a glance. */}
      <span className="relative flex size-1.5">
        <span className="absolute inline-flex size-full animate-ping rounded-full bg-primary-foreground opacity-75" />
        <span className="relative inline-flex size-1.5 rounded-full bg-primary-foreground" />
      </span>
      <ArrowUpCircleIcon className="size-3.5" />
      <span className="hidden sm:inline">
        {t("update.available")} {latest}
      </span>
      <span className="sm:hidden">{t("update.available")}</span>
    </Link>
  );
}
