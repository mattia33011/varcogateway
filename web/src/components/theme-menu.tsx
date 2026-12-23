// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { MonitorIcon, MoonIcon, SunIcon } from "lucide-react";

import { themes, useTheme, type Theme } from "@/components/theme";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

const options = {
  light: { label: "Light", Icon: SunIcon },
  dark: { label: "Dark", Icon: MoonIcon },
  system: { label: "System", Icon: MonitorIcon },
} satisfies Record<Theme, unknown>;

export function ThemeMenu({ className }: { className?: string }) {
  const { theme, setTheme } = useTheme();
  const { label, Icon } = options[theme];

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`Theme: ${label}`}
          className={className}
        >
          <Icon aria-hidden />
          Theme
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" side="right">
        <DropdownMenuRadioGroup
          value={theme}
          onValueChange={(value) => setTheme(value as Theme)}
        >
          {themes.map((name) => (
            <DropdownMenuRadioItem key={name} value={name}>
              {options[name].label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
