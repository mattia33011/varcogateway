// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useRef } from "react";
import { Outlet, useLocation } from "react-router";

import { AppSidebar } from "@/components/app-sidebar";
import { Brand } from "@/components/brand";
import {
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
} from "@/components/ui/sidebar";

const mainId = "main";

/**
 * After a change of page, focus moves to the new page: without it, a keyboard
 * or screen reader user is left on a link that is no longer there. Only the
 * path counts, so that switching tabs or filtering keeps the focus in place.
 */
function useFocusOnNavigation() {
  const { pathname } = useLocation();
  const previous = useRef(pathname);
  useEffect(() => {
    if (previous.current === pathname) {
      return;
    }
    previous.current = pathname;
    const main = document.getElementById(mainId);
    (main?.querySelector<HTMLElement>("h1") ?? main)?.focus({
      preventScroll: false,
    });
  }, [pathname]);
}

export function AppLayout() {
  useFocusOnNavigation();
  return (
    <SidebarProvider style={{ "--sidebar-width": "14.5rem" } as object}>
      <a
        href={`#${mainId}`}
        onClick={(event) => {
          // A hash would change the address the router knows about.
          event.preventDefault();
          document.getElementById(mainId)?.focus();
        }}
        className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-[60] focus:rounded-md focus:ring-2 focus:ring-ring focus:ring-offset-2 focus:ring-offset-background focus:bg-primary focus:px-3 focus:py-2 focus:text-primary-foreground"
      >
        Skip to content
      </a>
      <AppSidebar />
      <SidebarInset id={mainId} tabIndex={-1} className="min-w-0 outline-none">
        {/* On narrow screens the sidebar is a drawer. */}
        <div className="flex items-center gap-2 border-b px-3 py-2 md:hidden">
          <SidebarTrigger />
          <Brand />
        </div>
        <Outlet />
      </SidebarInset>
    </SidebarProvider>
  );
}
