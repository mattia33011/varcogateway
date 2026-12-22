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
import { NavLink, useMatch } from "react-router";

import { apisQuery, consumersQuery, meQuery } from "@/api/queries";
import { Brand } from "@/components/brand";
import { ThemeMenu } from "@/components/theme-menu";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from "@/components/ui/sidebar";
import { usePendingRequests } from "@/requests/use-requests";
import { SignOutButton } from "@/session/sign-out-button";

function NavItem({
  to,
  label,
  icon: Icon,
  count,
}: {
  to: string;
  label: string;
  icon: ComponentType<{ "aria-hidden": boolean }>;
  count?: number | undefined;
}) {
  const active = useMatch(`${to}/*`) !== null;
  const { setOpenMobile } = useSidebar();

  return (
    <SidebarMenuItem>
      <SidebarMenuButton
        asChild
        isActive={active}
        className="h-10 gap-3 rounded-sm px-3 text-sm data-[active=true]:font-semibold"
      >
        <NavLink to={to} onClick={() => setOpenMobile(false)}>
          <Icon aria-hidden />
          <span>{label}</span>
        </NavLink>
      </SidebarMenuButton>
      {count !== undefined && (
        <SidebarMenuBadge className="top-2! right-2 font-normal text-muted-foreground">
          {count}
        </SidebarMenuBadge>
      )}
    </SidebarMenuItem>
  );
}

export function AppSidebar() {
  // Counts are an addition: when they cannot be read, they are left out.
  const me = useQuery(meQuery);
  // A Developer has no Operator screens, and the lists would answer 403.
  const operator = me.data?.level !== "developer";
  const apis = useQuery({ ...apisQuery, enabled: operator });
  const consumers = useQuery({ ...consumersQuery, enabled: operator });
  const requests = usePendingRequests();

  return (
    <Sidebar>
      <SidebarHeader className="px-5 pt-6 pb-2">
        <Brand decorative className="self-start" />
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup className="px-3">
          <nav aria-label="Main">
            <SidebarMenu className="gap-0.5">
              <NavItem
                to="/apis"
                label="APIs"
                icon={ListIcon}
                count={apis.data?.length}
              />
              {!operator && (
                <NavItem
                  to="/applications"
                  label="My applications"
                  icon={KeyRoundIcon}
                />
              )}
              {operator && (
                <>
                  <NavItem
                    to="/consumers"
                    label="Consumers"
                    icon={UserRoundIcon}
                    count={consumers.data?.length}
                  />
                  <NavItem to="/history" label="History" icon={ClockIcon} />
                </>
              )}
              {requests.allowed && (
                <NavItem
                  to="/requests"
                  label="Requests"
                  icon={InboxIcon}
                  count={requests.count}
                />
              )}
            </SidebarMenu>
          </nav>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter className="p-3">
        <ThemeMenu />
        <SignOutButton
          variant="ghost"
          size="sm"
          className="justify-start font-normal text-muted-foreground"
        />
        {me.data && (
          <div className="px-3 pb-1 text-xs break-words text-muted-foreground">
            <p>{me.data.user}</p>
            {/* No action allowed at all: the person can only look. */}
            {operator && me.data.actions.length === 0 && (
              <p className="mt-1 font-medium text-foreground">
                Read-only access
              </p>
            )}
          </div>
        )}
      </SidebarFooter>
    </Sidebar>
  );
}
