# Il limite di richieste si conta in uno store, attraverso il Verificatore

Ogni replica del proxy conta da sola: con 3 repliche un limite di 5 al minuto ne lascia passare fino a 15. Con uno store facoltativo (`verifier.store`) il **Verificatore** conta le richieste di un'API per tutte le repliche insieme, e il limite vale in totale. I Gateway glielo chiedono con `extAuth`, che hanno già: il conteggio è codice di Varco, uguale per ogni Gateway, e un driver scrive solo dove chiedere.

Il limite per replica resta sempre al suo posto. Se lo store o il Verificatore non rispondono le richieste passano, ogni replica torna a contare da sola e il pannello dice che il totale non è garantito.

Lo store parla il protocollo Redis e lo porta l'Operatore: Varco non lo installa. Si usano solo comandi che Valkey, Redis e Dragonfly hanno tutti.

## Considered Options

- Il limite globale di ogni Gateway: scartato. Ognuno ha un servizio e una configurazione propri, su Envoy Gateway va acceso per l'intera installazione, e un terzo Gateway sarebbe da rifare.
- Il servizio di rate limit di Envoy (protocollo gRPC `rls`): scartato, è un secondo servizio da installare accanto al Verificatore, con una sua configurazione da scrivere.
- Dividere il limite per le repliche: scartato. Le connessioni non si distribuiscono in parti uguali, e le repliche cambiano.
- Fermare le richieste quando lo store non risponde: scartato. Un limite protegge il Backend, non decide chi entra.

## Consequences

- La finestra è fissa e comincia con la prima richiesta, senza orologi da allineare: attorno alla sua fine possono passare in poco tempo fino a due volte le richieste del limite.
- Il conteggio appartiene alla rotta e al limite: durante un cambio di indirizzo i due indirizzi contano separati, e un limite cambiato riparte da zero.
- Il confine dei driver ha in più `Capabilities.RateLimitShared`. Il limite sta accanto alle Chiavi in ciò che un driver genera, quindi la rotta se lo ricorda (annotazione `varcogateway.dev/shared-limit`): le Chiavi si aggiornano senza un Deploy.
- Ogni richiesta di un'API con un limite aspetta una risposta del Verificatore. Le API senza limite non cambiano.
- Chi, dentro il cluster, raggiunge il Verificatore può consumare il conteggio di un'API, non aprirla.
