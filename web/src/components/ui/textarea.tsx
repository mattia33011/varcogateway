import * as React from "react";
import { cn } from "cn";

import { focusRing, invalidRing } from "@/components/ui/focus";

function Textarea({ className, ...props }: React.ComponentProps<"textarea">) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(
        "min-h-20 w-full min-w-0 rounded-md border border-input bg-field px-3 py-2 text-base transition-colors selection:bg-primary selection:text-primary-foreground placeholder:text-muted-foreground disabled:cursor-not-allowed disabled:opacity-50 md:text-sm",
        focusRing,
        invalidRing,
        className,
      )}
      {...props}
    />
  );
}

export { Textarea };
