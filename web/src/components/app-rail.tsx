// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import {
  ClockIcon,
  InboxIcon,
  KeyRoundIcon,
  ListIcon,
  UserRoundIcon,
} from "lucide-react";
import type { ComponentType } from "react";
import { cn } from "cn";
import { Link, NavLink } from "react-router";

import { meQuery } from "@/api/queries";
import { ThemeMenu } from "@/components/theme-menu";
import { VarcoVersion } from "@/components/varco-version";
import { useIsMobile } from "@/hooks/use-mobile";
import { usePendingRequests } from "@/requests/use-requests";
import { SignOutButton } from "@/session/sign-out-button";

// The ring is dark on the mint, where the accent would not be seen.
const item =
  "relative flex min-h-[52px] min-w-0 flex-1 flex-col items-center justify-center gap-1 rounded-xl px-1 text-center text-xs font-semibold text-on-rail outline-none hover:bg-rail-hover hover:text-on-rail focus-visible:ring-2 focus-visible:ring-on-rail md:min-h-[60px] md:w-[72px] md:flex-none [&_svg]:size-4 [&_svg]:shrink-0";

function NavItem({
  to,
  label,
  icon: Icon,
  count,
}: {
  to: string;
  label: string;
  icon: ComponentType<{ "aria-hidden": boolean }>;
  /** Shown when there is something to do. */
  count?: number | undefined;
}) {
  return (
    <li className="flex flex-1 md:flex-none">
      <NavLink
        to={to}
        className={({ isActive }) =>
          cn(
            item,
            "group",
            isActive && "bg-on-rail text-rail hover:bg-on-rail hover:text-rail",
          )
        }
      >
        <Icon aria-hidden />
        <span>{label}</span>
        {count !== undefined && count > 0 && (
          <span
            data-count
            className="absolute top-1 left-1/2 ml-1.5 min-w-5 rounded-full bg-on-rail px-1.5 text-xs leading-5 text-rail tabular-nums group-aria-[current=page]:bg-rail group-aria-[current=page]:text-on-rail"
          >
            {count}
            <span className="sr-only"> waiting</span>
          </span>
        )}
      </NavLink>
    </li>
  );
}

/** Who is signed in, the theme, the way out and the version of Varco. */
function Account({ className }: { className?: string }) {
  const { data } = useQuery(meQuery);
  // No action allowed at all: the person can only look.
  const readOnly = data?.level !== "developer" && data?.actions.length === 0;
  return (
    <div className={className}>
      {readOnly && <p className="px-2 text-center text-xs">Read-only access</p>}
      <ThemeMenu className={item} />
      <SignOutButton
        variant="ghost"
        className={cn(item, "h-auto has-[>svg]:px-1")}
        {...(data && { title: `Signed in as ${data.user}` })}
      />
      <VarcoVersion />
      {data && (
        <p className="sr-only">
          Signed in as <span>{data.user}</span>
        </p>
      )}
    </div>
  );
}

/** On a phone, at the end of the page: the bar at the top holds the pages. */
export function PhoneAccount() {
  return useIsMobile() ? (
    <Account className="mt-auto flex items-center justify-center gap-2 border-t p-2 *:max-w-28 [&_button]:text-foreground [&_button]:hover:bg-accent [&_button]:hover:text-foreground [&_button]:focus-visible:ring-ring" />
  ) : null;
}

/** The pages of the panel, on the mint of the mark. */
export function AppRail() {
  const me = useQuery(meQuery);
  // A Developer has no Operator screens.
  const operator = me.data?.level !== "developer";
  const requests = usePendingRequests();
  const mobile = useIsMobile();

  return (
    <div className="flex shrink-0 flex-col items-center gap-1.5 bg-rail p-2 text-on-rail md:sticky md:top-0 md:h-svh md:w-[88px] md:overflow-y-auto md:py-4">
      {!mobile && (
        <Link
          to="/apis"
          aria-label="Varco, home"
          className="mb-3.5 rounded-[14px] outline-none focus-visible:ring-2 focus-visible:ring-on-rail focus-visible:ring-offset-2 focus-visible:ring-offset-rail"
        >
          {/* On a dark tile: the white bar is lost on the mint. */}
          <svg
            viewBox="0 0 64 64"
            aria-hidden
            className="size-14 rounded-[14px] bg-on-rail p-[9px]"
          >
            <path d="M5 8h14l10 48h-9Z" fill="#fff" />
            <path d="M59 8H45L35 56h9Z" className="fill-rail" />
            <circle cx="32" cy="20" r="5" className="fill-rail" />
          </svg>
        </Link>
      )}
      <nav aria-label="Main" className="w-full">
        <ul className="flex gap-0.5 md:flex-col md:items-center md:gap-1.5">
          <NavItem to="/apis" label="APIs" icon={ListIcon} />
          {operator ? (
            <>
              {requests.allowed && (
                <NavItem
                  to="/requests"
                  label="Requests"
                  icon={InboxIcon}
                  count={requests.count}
                />
              )}
              <NavItem to="/consumers" label="Consumers" icon={UserRoundIcon} />
              <NavItem to="/history" label="History" icon={ClockIcon} />
            </>
          ) : (
            <NavItem to="/applications" label="My apps" icon={KeyRoundIcon} />
          )}
        </ul>
      </nav>
      {!mobile && (
        <Account className="mt-auto flex flex-col items-center gap-1.5 [&_[role=alert]]:text-on-rail" />
      )}
    </div>
  );
}
