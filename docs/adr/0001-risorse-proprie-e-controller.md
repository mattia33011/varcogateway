# Risorse proprie (CRD) e controller, senza database

Il cluster è la fonte di verità, ma Varco non scrive direttamente rotte e policy: l'Operatore descrive l'intenzione in risorse proprie (`Api`, `Consumer`, `Key`) e un controller nel backend genera e mantiene le risorse della Gateway API e dell'implementazione. Nessuna delle implementazioni analizzate ha un oggetto Consumatore, una rotta senza protezione valida resta aperta, e scritture isolate lascerebbero stati a metà.

## Considered Options

- Solo risorse esistenti con etichette e annotazioni: meno codice all'inizio, scartata per gli stati incompleti e perché ogni driver dovrebbe ricostruire l'intenzione.

## Consequences

- L'installazione richiede il permesso di creare CRD.
- Varco è usabile anche con `kubectl` e git.
- Le modifiche manuali alle risorse generate vengono annullate.
- Il gruppo delle risorse (`varcogateway.dev`) è costoso da cambiare dopo la prima distribuzione.

Aggiornamento 2026-12-05: «senza database» vale per la configurazione. Sessioni e Storico stanno in un database, vedi [ADR 0003](0003-identita-del-pannello-e-database.md).
