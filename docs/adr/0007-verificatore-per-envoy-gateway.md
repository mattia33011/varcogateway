# Su Envoy Gateway le Chiavi le controlla un servizio di Varco

Envoy Gateway confronta una chiave solo con il suo testo in chiaro, e Varco conserva solo l'hash. Per i Gateway con il driver `envoy-gateway` il chart installa il **Verificatore**: un servizio a parte dal pannello, in 2 repliche, a cui il proxy chiede a ogni richiesta di un'API Protetta se la Chiave è valida (`extAuth` della `SecurityPolicy`). Legge gli hash dai `ConfigMap` che Varco scrive già per agentgateway, non scrive nulla e non registra le richieste. Se non risponde, le API Protette rifiutano tutto.

La policy da sola non basta. In Envoy la protezione è un filtro del listener, e la rotta arriva per un'altra via: una connessione aperta prima del Deploy resta sul listener vecchio, che riceve la rotta nuova senza il filtro. Sul cluster una richiesta senza Chiave ha avuto 200 fino a 20 secondi dopo il Deploy. Perciò la rotta di un'API Protetta ha un **cancello**: la regola che porta al Backend chiede un header che solo il Verificatore aggiunge, con un valore che chi chiama non conosce, e ogni altra richiesta finisce al Verificatore, che risponde 503. Senza filtro nessuno raggiunge il Backend, qualunque sia l'ordine in cui il proxy riceve le cose.

## Considered Options

- Scrivere le Chiavi in chiaro in un `Secret` (`apiKeyAuth`), come previsto nell'ADR 0002: scartata. Chi legge i `Secret` del namespace leggerebbe le Chiavi, quelle esistenti non funzionerebbero e il valore dovrebbe passare dal pannello al cluster.
- JWT al posto delle Chiavi: scartata, ogni applicazione dovrebbe cambiare e una revoca varrebbe solo alla scadenza.
- Il controllo dentro il pannello: scartata, il pannello è una replica sola e un suo aggiornamento fermerebbe le API.
- gRPC al posto di HTTP tra proxy e Verificatore: scartata, porta dipendenze nuove senza un vantaggio per una domanda da un header.
- Aspettare che le connessioni vecchie finiscano prima di scrivere la rotta: scartata, il tempo dipende dalla configurazione del proxy, che Varco non legge, e un cambio successivo riaprirebbe la finestra.
- Offrire solo API Pubbliche: era il ripiego se la finestra non si fosse chiusa.

## Consequences

- Su Envoy Gateway il traffico delle API Protette dipende da un servizio di Varco. Il pannello può restare spento.
- La Chiave viaggia in chiaro dentro il cluster, dal proxy al Verificatore, come già dal Gateway a un Backend in HTTP.
- Il valore che apre il cancello è scritto nella `HTTPRoute`. Chi può leggerla può passare solo da una connessione rimasta sul listener vecchio; chi può scriverla può già aprire l'API.
- Un Deploy può dare un 500 o 503 alla prima richiesta di una connessione aperta prima, anche con una Chiave valida: è il prezzo di restare chiusi.
- Il confine dei driver ha un elemento in più, `Output.Gate`, che il nucleo traduce in due regole. agentgateway non lo usa.
- Aggiorna l'ADR 0002: il passaggio in chiaro alla creazione della Chiave non serve più.
