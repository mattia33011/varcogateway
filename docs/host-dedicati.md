# Gli host dati a Varco devono essere dedicati

Per ogni host che usa, Varco crea un `ListenerSet` con un listener che porta quel nome. Il nome esatto ha la precedenza sui listener meno precisi dello stesso `Gateway`: **il `ListenerSet` prende l'intero host, sulla sua porta**, non il solo prefisso dell'API. Le rotte altrui che rispondevano su quell'host smettono di rispondere, anche con prefissi diversi.

Ogni host elencato nella configurazione (`gatewayClasses[].gateways[].hosts`) deve quindi essere servito solo da Varco.

## Cosa controlla Varco

Prima di creare il `ListenerSet` di un host, Varco rifiuta il Deploy (`hostInUse`, con il nome della risorsa) se sullo stesso `Gateway` trova:

- un listener, del `Gateway` o di un `ListenerSet` altrui ammesso, con esattamente quel nome, su qualunque porta;
- sulla porta che Varco prende, cioè la 80 per un host con `protocol: HTTP` e la 443 per uno con `protocol: HTTPS`, una `HTTPRoute` o `GRPCRoute` che può rispondere su quell'host: lo nomina, lo comprende con un nome jolly, oppure **non dichiara host** ed è attaccata a un listener senza nome o con un jolly che lo comprende;
- su altre porte, una rotta che nomina esattamente quell'host.

Per un host `HTTPS`, quindi, un reindirizzamento generico da HTTP sulla porta 80 non è d'intralcio: su quella porta Varco non prende nulla, e il reindirizzamento continua a rispondere.

Una rotta generica senza `hostnames` (per esempio una pagina di cortesia su tutto il `Gateway`) blocca quindi ogni host sulla cui porta risponde: va ristretta con `hostnames`, oppure legata con `sectionName` a un listener che non comprende gli host di Varco.

Conta ciò che le risorse dichiarano, nei namespace che i listener ammettono, anche se l'implementazione non le ha accettate.

## Limiti

- Il controllo avviene solo quando Varco sta per creare il `ListenerSet`. Chi rivendica dopo un host già di Varco non riceve traffico finché il `ListenerSet` esiste, e non fa togliere le API.
- Quando l'ultima API di un host viene ritirata, eliminata o spostata, Varco elimina il `ListenerSet` e **le rotte altrui che nominano l'host, o lo servono genericamente, tornano a rispondere**.
- Il `ListenerSet` resta finché la versione deployata di un'API nomina l'host, anche se quell'API è in Errore, e finché una rotta vi è attaccata.
- Tra il controllo e la creazione resta una finestra molto breve.

## Permessi

Il controllo richiede `list` su `httproutes`, `grpcroutes` e `listenersets` nei namespace che il `Gateway` e i suoi listener ammettono: solo quello del `Gateway` con `from: Same`, quelli selezionati (più `list` su `namespaces`) con `Selector`, tutto il cluster con `All`. Senza permesso il Deploy è rifiutato.
