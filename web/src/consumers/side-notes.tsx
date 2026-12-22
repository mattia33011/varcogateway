// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

const notes = [
  {
    title: "Revocation takes a moment",
    text: "A revoked Key stops working when the Gateway refuses it. Until then it shows as Revoking, usually for about 12 seconds, and it goes once the Gateway has confirmed.",
  },
  {
    title: "The Backend does not see the Key",
    text: "The check is done at the Gateway. The header that carries the Key is not forwarded to the Backend.",
  },
  {
    title: "Deleting a Consumer",
    text: "It revokes all the Keys of the Consumer and removes its Accesses.",
  },
];

/** What is true of Keys, said once under the table. */
export function SideNotes() {
  return (
    <ul
      aria-label="How Keys work"
      className="grid grid-cols-1 gap-4 md:grid-cols-3"
    >
      {notes.map(({ title, text }) => (
        <li
          key={title}
          className="flex flex-col gap-1.5 rounded-lg border bg-card p-4"
        >
          <h2 className="text-sm font-semibold">{title}</h2>
          <p className="text-[13px] text-muted-foreground">{text}</p>
        </li>
      ))}
    </ul>
  );
}
