// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";

import type { Schemas } from "@/api/client";
import {
  changedFields,
  externalHostRefusal,
  fieldOfPath,
  rebase,
  sameSpec,
  toForm,
  toSpec,
  validate,
  type FormValues,
} from "@/apis/spec-form";

const full: Schemas["ApiSpec"] = {
  address: {
    gateway: { namespace: "gateways", name: "public" },
    host: "api.example.com",
    pathPrefix: "/orders",
  },
  backend: {
    type: "service",
    service: { namespace: "shop", name: "orders", port: 8080 },
  },
  protection: "protected",
  rateLimit: { requests: 600, unit: "minute" },
  cors: {
    allowedOrigins: ["https://app.example.com", "http://localhost:5173"],
    allowedMethods: ["GET", "POST"],
    allowedHeaders: ["X-Trace"],
  },
  rewritePrefix: "/v2",
  timeoutSeconds: 30,
};

const form = (patch: Partial<FormValues> = {}): FormValues => ({
  ...toForm(full),
  ...patch,
});

describe("draft and form", () => {
  it("keeps a full draft as it is", () => {
    expect(toSpec(toForm(full))).toEqual(full);
  });

  it("keeps a new draft as it is", () => {
    expect(toSpec(toForm({ protection: "protected" }))).toEqual({
      protection: "protected",
    });
  });

  it("keeps an external backend", () => {
    const spec: Schemas["ApiSpec"] = {
      protection: "public",
      backend: {
        type: "external",
        external: { host: "weather.example.com", port: 443, tls: false },
      },
    };
    expect(toSpec(toForm(spec))).toEqual(spec);
  });

  it("sends only the backend that matches the type", () => {
    expect(
      toSpec(form({ backendType: "external", externalHost: "x.example.com" }))
        .backend,
    ).toEqual({
      type: "external",
      external: { host: "x.example.com", tls: true },
    });
  });

  it("leaves out what is empty, and trims", () => {
    expect(
      toSpec(
        form({
          host: "",
          pathPrefix: " /orders ",
          serviceNamespace: "",
          serviceName: "",
          servicePort: "",
          limitRequests: "",
          corsOrigins: " ",
          pathMode: "keep",
          timeoutSeconds: "",
        }),
      ),
    ).toEqual({
      address: {
        gateway: { namespace: "gateways", name: "public" },
        pathPrefix: "/orders",
      },
      protection: "protected",
    });
  });
});

describe("calls from the browser", () => {
  it("reads lists however they are typed", () => {
    expect(
      toSpec(
        form({
          corsOrigins: "https://a.example,  https://b.example",
          corsMethods: "get post",
          corsHeaders: "",
        }),
      ).cors,
    ).toEqual({
      allowedOrigins: ["https://a.example", "https://b.example"],
      allowedMethods: ["GET", "POST"],
    });
  });

  it("does not count spaces as a change", () => {
    expect(
      sameSpec(
        form({ corsMethods: "GET, POST" }),
        form({ corsMethods: "get,post " }),
      ),
    ).toBe(true);
  });

  it.each([
    [{ corsOrigins: "https://a.example/path" }, "corsOrigins"],
    [{ corsOrigins: "a.example" }, "corsOrigins"],
    [{ corsOrigins: "*, https://a.example" }, "corsOrigins"],
    [{ corsOrigins: "https://a.example https://a.example" }, "corsOrigins"],
    [{ corsMethods: "FETCH" }, "corsMethods"],
    [{ corsHeaders: "a:b" }, "corsHeaders"],
  ])("refuses %j", (patch, field) => {
    expect(Object.keys(validate(form(patch)))).toEqual([field]);
  });

  it("accepts every origin", () => {
    expect(validate(form({ corsOrigins: "*", corsHeaders: "*" }))).toEqual({});
  });
});

describe("the path the backend receives", () => {
  it.each([
    [undefined, "keep", ""],
    ["/", "remove", ""],
    ["/v2", "replace", "/v2"],
  ] as const)("opens %s as %s, and back", (rewrite, pathMode, prefix) => {
    const { rewritePrefix: _, ...rest } = full;
    const spec = rewrite ? { ...rest, rewritePrefix: rewrite } : rest;
    const values = toForm(spec);
    expect(values).toMatchObject({ pathMode, rewritePrefix: prefix });
    expect(toSpec(values)).toEqual(spec);
  });

  it("asks for the path that replaces the prefix, and only then", () => {
    expect(validate(form({ rewritePrefix: " " }))).toHaveProperty(
      "rewritePrefix",
    );
    for (const pathMode of ["keep", "remove"] as const) {
      expect(validate(form({ pathMode, rewritePrefix: "" }))).toEqual({});
    }
  });

  it("takes a replacement with a slash for a removal", () => {
    expect(
      sameSpec(
        form({ rewritePrefix: "/" }),
        form({ pathMode: "remove", rewritePrefix: "" }),
      ),
    ).toBe(true);
  });

  it("carries the whole choice over a draft changed elsewhere", () => {
    expect(
      rebase(
        form(),
        form({ rewritePrefix: "/mine" }),
        form({ pathMode: "remove", rewritePrefix: "" }),
      ),
    ).toEqual(form({ rewritePrefix: "/mine" }));
  });

  it("finds the field that is on the page", () => {
    expect(fieldOfPath("draft.rewritePrefix", form())).toBe("rewritePrefix");
    expect(
      fieldOfPath("draft.rewritePrefix", form({ pathMode: "remove" })),
    ).toBe("pathMode");
  });
});

describe("format of the fields", () => {
  const errors = (patch: Partial<FormValues>) =>
    Object.keys(validate(form(patch)));

  it("accepts a full draft and an empty one", () => {
    expect(validate(form())).toEqual({});
    expect(validate(toForm({ protection: "protected" }))).toEqual({});
  });

  it.each(["/", "/orders", "/orders/", "/a.b/~c", "/a%20b", "/a/.well-known"])(
    "accepts the path %s",
    (pathPrefix) => {
      expect(errors({ pathPrefix })).toEqual([]);
    },
  );

  it.each([
    "orders",
    "/a b",
    "/a?x=1",
    "/a#x",
    "/a//b",
    "/./a",
    "/a/..",
    "/a/.",
    "/a%2fb",
    "/a%2Fb",
    "/a/%2e%2E/b",
    "/a/.%2e",
    "/a/%2e/b",
    "/a%00b",
    "/a%5cb",
    "/a%7F",
    "/a%zz",
    `/${"a".repeat(1024)}`,
  ])("refuses the path %s", (path) => {
    expect(errors({ pathPrefix: path })).toEqual(["pathPrefix"]);
    expect(errors({ rewritePrefix: path })).toEqual(["rewritePrefix"]);
  });

  it.each([
    "Weather.example.com",
    "*.example.com",
    "https://example.com",
    "example.com:443",
    "example..com",
    "-a.example.com",
    `${"a".repeat(64)}.example.com`,
  ])("refuses the external host %s", (externalHost) => {
    expect(errors({ backendType: "external", externalHost })).toEqual([
      "externalHost",
    ]);
  });

  // The same lists as TestExternalHostRefusal in api/v1alpha1: the panel and the
  // server agree on what keeps the proxy off itself.
  it.each([
    "localhost",
    "api.localhost",
    "127.0.0.1",
    "127.1.2.3",
    "0.0.0.0",
    "0.1.2.3",
    "169.254.169.254",
    "2130706433",
    "127.1",
    "0x7f.0.0.1",
    "1.2.3",
    "010.0.0.1",
    "1.2.3.4.5",
    "example.123",
    "300.1.1.1",
  ])(
    "refuses the external host %s as the proxy itself or no address",
    (externalHost) => {
      expect(errors({ backendType: "external", externalHost })).toEqual([
        "externalHost",
      ]);
      expect(externalHostRefusal(externalHost)).toBeTruthy();
    },
  );

  it.each([
    "partner.example.com",
    "a",
    "echo.outside.svc.cluster.local",
    "10.1.2.3",
    "192.168.0.1",
    "172.16.5.4",
    "203.0.113.9",
    "1password.example.com",
    "x1.example",
    "host-1",
    "100.64.0.1",
  ])("accepts the external host %s", (externalHost) => {
    expect(errors({ backendType: "external", externalHost })).toEqual([]);
  });

  it("lets a host that reaches the proxy stand in the backend that is not used", () => {
    expect(
      errors({ backendType: "service", externalHost: "localhost" }),
    ).toEqual([]);
  });

  it.each(["Shop", "a_b", "-a", "a-", "a".repeat(64)])(
    "refuses the name %s",
    (name) => {
      expect(errors({ serviceNamespace: name, serviceName: name })).toEqual([
        "serviceNamespace",
        "serviceName",
      ]);
    },
  );

  it.each(["0", "65536", "-1", "1.5", "80a", "1e3"])(
    "refuses the port %s",
    (port) => {
      expect(errors({ servicePort: port })).toEqual(["servicePort"]);
      expect(errors({ backendType: "external", externalPort: port })).toEqual([
        "externalPort",
      ]);
    },
  );

  it.each(["0", "100000", "30s", "1.5"])("refuses the timeout %s", (value) => {
    expect(errors({ timeoutSeconds: value })).toEqual(["timeoutSeconds"]);
  });

  it.each(["0", "-5", "ten", "2147483648"])("refuses the limit %s", (value) => {
    expect(errors({ limitRequests: value })).toEqual(["limitRequests"]);
  });

  it("does not judge the backend that is not used", () => {
    expect(errors({ externalHost: "NOT VALID" })).toEqual([]);
  });
});

describe("differences", () => {
  it("ignores what is not used", () => {
    expect(sameSpec(form(), form({ externalHost: "x.example.com" }))).toBe(
      true,
    );
    expect(
      sameSpec(
        form({ limitRequests: "" }),
        form({ limitRequests: "", limitUnit: "second" }),
      ),
    ).toBe(true);
  });

  it("lists what changed", () => {
    expect(
      changedFields(
        form(),
        form({ servicePort: "9090", protection: "public" }),
      ),
    ).toEqual(["servicePort", "protection"]);
  });
});

describe("keeping edits over a draft changed elsewhere", () => {
  it("keeps both changes where they do not overlap", () => {
    expect(
      rebase(
        form(),
        form({ pathPrefix: "/mine" }),
        form({ servicePort: "81" }),
      ),
    ).toEqual(form({ pathPrefix: "/mine", servicePort: "81" }));
  });

  it("prefers the edits where both changed the same field", () => {
    expect(
      rebase(
        form(),
        form({ pathPrefix: "/mine" }),
        form({ pathPrefix: "/theirs" }),
      ).pathPrefix,
    ).toBe("/mine");
  });
});

describe("fields named by the backend", () => {
  it.each([
    ["address", "gateway"],
    ["address.pathPrefix", "pathPrefix"],
    ["backend.service.port", "servicePort"],
    ["backend.external.host", "externalHost"],
    ["draft.address.host", "host"],
    ["spec.draft.timeoutSeconds", "timeoutSeconds"],
    ["rateLimit", "limitRequests"],
    ["draft.cors.allowedOrigins", "corsOrigins"],
  ])("finds %s", (path, field) => {
    expect(fieldOfPath(path, form())).toBe(field);
  });

  it("points a missing backend to the field of its type", () => {
    expect(fieldOfPath("backend", form())).toBe("serviceName");
    expect(fieldOfPath("backend", form({ backendType: "external" }))).toBe(
      "externalHost",
    );
  });

  it("does not guess", () => {
    expect(fieldOfPath("something.else", form())).toBeUndefined();
    expect(fieldOfPath(undefined, form())).toBeUndefined();
  });
});
