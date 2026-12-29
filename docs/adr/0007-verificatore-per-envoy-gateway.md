# Su Envoy Gateway le Chiavi le controlla un servizio di Varco

Envoy Gateway confronta una chiave solo con il suo testo in chiaro, e Varco conserva solo l'hash. Per i Gateway con il driver `envoy-gateway` il chart installa il **Verificatore**: un servizio a parte dal pannello, in 2 repliche, a cui il proxy chiede a ogni richiesta di un'API Protetta se la Chiave è valida (`extAuth` della `SecurityPolicy`). Legge gli hash dai `ConfigMap` che Varco scrive già per agentgateway, non registra le richieste e scrive solo l'ultimo giorno d'uso di una Chiave ([ADR 0009](0009-ultimo-uso-di-una-chiave.md)). Se non risponde, le API Protette rifiutano tutto.

La policy da sola non basta. In Envoy la protezione è un filtro del listener, e la rotta arriva per un'altra via: una connessione aperta prima del Deploy resta sul listener vecchio, che riceve la rotta nuova senza il filtro. Sul cluster una richiesta senza Chiave ha avuto 200 fino a 20 secondi dopo il Deploy. Perciò la rotta di un'API Protetta ha un **cancello**: la regola che porta al Backend chiede un header che solo il Verificatore aggiunge, con un valore che chi chiama non conosce, e ogni altra richiesta finisce al Verificatore, che risponde 503. Senza filtro nessuno raggiunge il Backend, qualunque sia l'ordine in cui il proxy riceve le cose.

Le API Protette di un Gateway hanno **una sola** `SecurityPolicy`, che sceglie le rotte da un'etichetta. In Envoy Gateway ogni policy è un filtro del listener: con una policy per rotta ogni API aggiunta o tolta sostituiva il listener e, dopo circa un minuto, chiudeva i WebSocket aperti di tutte le altre. Il Verificatore riconosce l'API dall'host e dal percorso della richiesta, come fa il Gateway per scegliere la rotta; se sbagliasse risponderebbe con il valore del cancello di un'altra rotta, che non apre nulla. Una rotta per host che non risponde mai (`<ListenerSet>.hold`) tiene nel listener anche i filtri di CORS, limite di frequenza e autorizzazione. Le risposte ai browser (CORS) stanno nella rotta, perché la policy non è di una sola API.

## Considered Options

- Scrivere le Chiavi in chiaro in un `Secret` (`apiKeyAuth`), come previsto nell'ADR 0002: scartata. Chi legge i `Secret` del namespace leggerebbe le Chiavi, quelle esistenti non funzionerebbero e il valore dovrebbe passare dal pannello al cluster.
- JWT al posto delle Chiavi: scartata, ogni applicazione dovrebbe cambiare e una revoca varrebbe solo alla scadenza.
- Il controllo dentro il pannello: scartata, il pannello è una replica sola e un suo aggiornamento fermerebbe le API.
- gRPC al posto di HTTP tra proxy e Verificatore: scartata, porta dipendenze nuove senza un vantaggio per una domanda da un header.
- Aspettare che le connessioni vecchie finiscano prima di scrivere la rotta: scartata, il tempo dipende dalla configurazione del proxy, che Varco non legge, e un cambio successivo riaprirebbe la finestra.
- Una `SecurityPolicy` per rotta, com'era nella `0.6.0-rc.1`: scartata, ogni Deploy chiudeva le connessioni lunghe delle altre API.
- Offrire solo API Pubbliche: era il ripiego se la finestra non si fosse chiusa.

## Consequences

- Su Envoy Gateway il traffico delle API Protette dipende da un servizio di Varco. Il pannello può restare spento.
- La Chiave passa dal proxy al Verificatore dentro il cluster: in chiaro nella `0.6.0-rc.1`, poi sempre cifrata ([ADR 0008](0008-chiamate-a-varco-cifrate.md)).
- Il valore che apre il cancello è scritto nella `HTTPRoute`. Chi può leggerla può passare solo da una connessione rimasta sul listener vecchio; chi può scriverla può già aprire l'API.
- Quando il listener cambia lo stesso (la prima API di un Gateway, l'ultima, il Verificatore senza repliche pronte, un host HTTPS nuovo) la prima richiesta di una connessione aperta prima può avere un 500 o 503, anche con una Chiave valida: è il prezzo di restare chiusi.
- Il confine dei driver ha in più `Output.Gate`, che il nucleo traduce in due regole, `Common`, le risorse condivise da un Gateway, e l'etichetta e il CORS della rotta. agentgateway non li usa.
- In un aggiornamento dalla `0.6.0-rc.1` la policy di ogni rotta resta per 2 minuti accanto a quella comune, e vale lei perché è più vecchia: i Verificatori possono essere aggiornati dopo il pannello, e tutti sanno rispondere alle sue domande.
- Aggiorna l'ADR 0002: il passaggio in chiaro alla creazione della Chiave non serve più.
