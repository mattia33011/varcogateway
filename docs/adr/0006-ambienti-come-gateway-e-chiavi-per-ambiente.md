# Un ambiente è un gruppo di Gateway, e una Chiave ne apre uno solo

Gli Ambienti sono un elenco ordinato nella configurazione, e ogni Gateway ne ha uno. L'API è nell'Ambiente del suo Gateway: non è un campo dell'API, così non può contraddire l'indirizzo. La Promozione copia ciò che è Deployato di un'API Pronta nella Bozza di un'altra API, e il legame resta scritto nella seconda (`spec.promotedFrom`).

Una Chiave nuova apre le API di un solo Ambiente. Varco dà a ogni rotta solo gli hash delle Chiavi del suo Ambiente, quindi è il Gateway a rifiutare le altre. Le Chiavi già esistenti continuano ad aprirli tutti: un aggiornamento non deve fermare nessuna applicazione.

## Considered Options

- Una sola API con più versioni, una per Ambiente: scartata perché Accessi, stato e verifica sono di un solo indirizzo, e ogni API esistente avrebbe dovuto cambiare forma.
- Un'etichetta libera sull'API: scartata perché direbbe "produzione" di un'API esposta sul Gateway di staging.
- Un Varco per Ambiente: resta possibile, ma non permette di confrontare e promuovere.
- Chiavi valide in tutti gli Ambienti: scartata perché una Chiave di prova, di solito meno custodita, aprirebbe la produzione.
- Copiare anche il Backend: scartata perché la produzione finirebbe per chiamare il servizio di staging senza che nessuno se ne accorga.

## Consequences

- Dopo la prima Promozione l'API nuova non si può Deployare finché non si sceglie il Backend.
- Spostare un'API su un Gateway di un altro Ambiente cambia le Chiavi che la aprono.
- L'Ambiente di una Chiave non si può cambiare: si sostituisce la Chiave.
- Solo il pannello pretende l'Ambiente: una Chiave fatta con `kubectl` senza apre tutto.
