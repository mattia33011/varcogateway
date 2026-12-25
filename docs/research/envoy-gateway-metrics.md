# Envoy Gateway: che cosa dicono le metriche di una API

Ricerca per la issue 64. Data: 2026-12-25. Versioni: **Envoy Gateway v1.10.1**, che distribuisce **Envoy v1.40.2** ([shared_types.go#L30](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/shared_types.go#L30)); confronto con agentgateway 1.8.1.

**Metodo.** Solo documentazione ufficiale e sorgenti a quei tag. **Nulla è stato provato su un cluster.** Ogni fatto è segnato **[doc]** (documentato), **[codice]** (letto nei sorgenti) o **[dedotto]** (ricavato, non verificato).

Nei nomi: `<ns>` è il namespace di Varco, `<rotta>` la `HTTPRoute`. In un'API Protetta `rule/0` porta al Backend e `rule/1` al Verificatore (il cancello, `internal/controller/resources.go`); una Pubblica ha solo `rule/0`.

## 1. Risposte

1. **Quali metriche.** C'è una serie per cluster di Envoy, e Envoy Gateway crea un cluster **per ogni regola di ogni rotta**: di fatto una serie per rotta e regola, nel label `envoy_cluster_name="httproute/<ns>/<rotta>/rule/<n>"`. Bastano per richieste, errori del Backend, rifiuti senza Chiave e latenza. **Non per i 429** del limite locale: il loro contatore è unico per tutto il proxy.
2. **Che cosa impostare in `EnvoyProxy`.** Niente: Prometheus è acceso senza alcun `EnvoyProxy`. La risorsa è di chi amministra il Gateway, che però può togliere o rinominare queste serie (§2.5).
3. **Distinguere i rifiuti.** 401 del Verificatore e 503 del cancello: **sì**, stanno su `rule/1`, le risposte del Backend su `rule/0`. 503 perché il Verificatore non risponde: **sì**, contatore a parte. 429 del limite: **non direttamente**; per un'API Protetta si può stimare per differenza, per una Pubblica no.
4. **Due regole, due rotte.** Due regole sono due serie, utili proprio a distinguere. Le due rotte di un cambio di indirizzo **non** hanno serie della stessa forma: il punto in `varco-<api>.2` rompe l'estrazione del label, e un pezzo del nome della rotta finisce **nel nome della metrica** (§2.4). Non è solo transitorio: dopo un cambio di indirizzo l'API resta sul nome `.2` fino al successivo.
5. **Raccolta e Gateway.** Ogni pod del proxy espone `/stats/prometheus` sulla porta 19001. Le metriche **non nominano il Gateway**: lo dicono solo le etichette del pod, se chi configura Prometheus le copia. Con il `PodMonitor` di esempio non arrivano.
6. **Confronto.** Con agentgateway bastano un contatore e un istogramma con `route`, `gateway`, `status`, `reason`. Qui servono più metriche, il motivo si ricava dalla regola, la latenza è in millisecondi: `driver.TrafficMetrics`, com'è, non basta (§3).

## 2. Prove

### 2.1 Le serie per rotta

| Fatto | Fonte |
|---|---|
| Il cluster si chiama `httproute/<ns>/<rotta>/rule/<n>` | [codice] [helpers.go#L621-L641](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/helpers.go#L621-L641) |
| È anche il nome predefinito nelle statistiche | [doc] [envoyproxy_metric_types.go#L64-L80](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoyproxy_metric_types.go#L64-L80) |
| Il router conta per cluster lo stato di ogni risposta finale; quelle ritentate vanno in `retry.*` | [doc] [cluster stats](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/upstream/cluster_manager/cluster_stats) |
| Conta anche i 503 e i 504 che produce da sé (nessun host sano, timeout, connessione interrotta) | [codice] [router.cc#L1085-L1089](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/router/router.cc#L1085-L1089), [#L1571-L1580](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/router/router.cc#L1571-L1580) |
| `upstream_rq_time` è in millisecondi, dalla fine della richiesta del chiamante alla fine della risposta del Backend: il tempo del Verificatore non c'è | [codice] [router.cc#L2177-L2215](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/router/router.cc#L2177-L2215) |
| Bucket: 0,5 1 5 10 25 50 100 250 500 1000 2500 5000 10000 30000… ms | [codice] [histogram_impl.cc#L138-L142](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/stats/histogram_impl.cc#L138-L142) |

Dalle regole di estrazione ([well_known_names.cc#L68-L71](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/config/well_known_names.cc#L68-L71), [#L149](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/config/well_known_names.cc#L149)) i nomi in Prometheus sono **[dedotto]**:

- `envoy_cluster_upstream_rq{envoy_cluster_name, envoy_response_code="401"}`
- `envoy_cluster_upstream_rq_xx{envoy_cluster_name, envoy_response_code_class="5"}`
- `envoy_cluster_upstream_rq_completed{envoy_cluster_name}`
- `envoy_cluster_upstream_rq_time_bucket{envoy_cluster_name, le}`
- `envoy_cluster_ext_authz_ok`, `_denied`, `_error` con `envoy_cluster_name`

La forma `envoy_cluster_…{envoy_cluster_name="httproute/<ns>/<rotta>/rule/0"}` è quella usata dalle prove di Envoy Gateway ([retry.go#L57](https://github.com/envoyproxy/gateway/blob/v1.10.1/test/e2e/tests/retry.go#L57)).

Esiste anche una statistica per rotta, `BackendTrafficPolicy.spec.telemetry.metrics.routeStatName`, spenta di default ([doc] [backendtrafficpolicy_types.go#L192-L205](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/backendtrafficpolicy_types.go#L192-L205)). Non aggiunge nulla: la scrive lo stesso router, dopo i filtri, quindi non vede 401 e 429 ([codice] [codes.cc#L121-L130](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/http/codes.cc#L121-L130)).

### 2.2 Chi ha risposto

`ext_authz` sceglie il cluster su cui contare **prima** di interrogare il Verificatore ([codice] [ext_authz.cc#L508](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_authz/ext_authz.cc#L508)). In quel momento la richiesta non ha `x-varco-pass` e corrisponde a `rule/1`; la rotta si ricalcola dopo. Quindi **[dedotto]**:

| Che cosa è successo | Dove si vede |
|---|---|
| Chiave valida | `ext_authz_ok` su `rule/1`, poi lo stato su `rule/0` |
| 401 del Verificatore | `ext_authz_denied` su `rule/1`, e anche `upstream_rq` con codice 401 su `rule/1` ([codice] [#L1082-L1101](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_authz/ext_authz.cc#L1082-L1101)) |
| 401 del Backend | `upstream_rq` 401 su `rule/0` |
| Il Verificatore non risponde, o risponde 5xx: 503 | solo `ext_authz_error` su `rule/1` ([codice] [#L1166-L1168](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_authz/ext_authz.cc#L1166-L1168), [5xx](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/ext_authz_http_impl.cc#L421-L425)) |
| 503 del cancello (connessione vecchia, senza filtro) | `upstream_rq` 503 su `rule/1`, senza `ext_authz_*` |
| 503 del Backend, o Backend irraggiungibile | `upstream_rq` 503 su `rule/0`; i due casi non si distinguono, e Varco li somma già |
| 429 del limite locale | nessuna serie per rotta (§2.3) |
| 429 del Backend | `upstream_rq` 429 su `rule/0` |
| Risposta a un preflight CORS | nessuna serie per rotta: il filtro CORS gira prima ([codice] [httpfilters.go#L107-L118](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/httpfilters.go#L107-L118)) |

**Caso cieco.** Se il Service del Backend non ha endpoint pronti, Envoy Gateway sostituisce la regola con una risposta 503 diretta, senza cluster ([codice] [route.go#L431-L443](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/route.go#L431-L443), [#L3317-L3320](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/route.go#L3317-L3320)), e il router risponde prima di contare per cluster ([codice] [router.cc#L534-L545](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/router/router.cc#L534-L545)). Questi 503 **non compaiono tra gli errori del Backend** [dedotto]. agentgateway li conta (`NoHealthyBackend`). Lo stesso vale per il 500 dato a tutti quando la policy non è valida, per esempio senza Verificatori pronti.

Le richieste di prova di Varco senza Chiave si contano tra i rifiuti, come con agentgateway.

### 2.3 Il 429

Envoy Gateway dà a tutti i limiti locali lo stesso prefisso, `http_local_rate_limiter` ([codice] [local_ratelimit.go#L29](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/local_ratelimit.go#L29)), e la configurazione per rotta conta nello scope del processo ([codice] [config.cc](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/local_ratelimit/config.cc)). Resta un solo `envoy_http_local_rate_limit_enforced` per proxy, somma di tutte le API [dedotto].

La documentazione di Envoy dice che i 429 vanno anche nelle statistiche del cluster ([doc] [local rate limit](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/http/http_filters/local_rate_limit_filter)). Il codice non lo fa: manda una risposta locale e basta ([codice] [local_ratelimit.cc#L201-L234](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/local_ratelimit/local_ratelimit.cc#L201-L234)). **Documentazione e codice si contraddicono: va provato.**

Il limite **globale** invece conta per cluster: `ratelimit.over_limit` e un 429 in `upstream_rq` ([codice] [ratelimit.cc#L249-L262](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ratelimit/ratelimit.cc#L249-L262)). Un contatore condiviso fatto con il limite globale di Envoy Gateway darebbe quindi anche i 429 per API, su `rule/0` [dedotto].

### 2.4 Il punto nel nome della rotta

Envoy ricava `envoy_cluster_name` spezzando la statistica sui punti e prendendo **un solo pezzo** dopo `cluster` ([codice] [well_known_names.cc#L149](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/config/well_known_names.cc#L149), [tag_extractor_impl.cc#L215-L299](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/stats/tag_extractor_impl.cc#L215-L299)). Per `varco-orders.2` [dedotto]:

```
statistica   cluster.httproute/<ns>/varco-orders.2/rule/0.upstream_rq_200
atteso       envoy_cluster_upstream_rq{envoy_cluster_name="httproute/<ns>/varco-orders.2/rule/0", ...}
risultato    envoy_cluster_2_rule_0_upstream_rq{envoy_cluster_name="httproute/<ns>/varco-orders", ...}
```

Envoy 1.40 ha un'estrazione che conserva i punti, ma è spenta e comunque non si attiva se ci sono `stats_tags` propri ([codice] [server.cc#L484-L496](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/server/server.cc#L484-L496)); Envoy Gateway li mette sempre ([codice] [bootstrap.yaml.tpl#L20-L30](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/bootstrap/bootstrap.yaml.tpl#L20-L30)).

Durante un cambio di indirizzo un'API Protetta ha quindi quattro gruppi di serie: due regole con il nome atteso e due con il nome storpiato. Nessuna collisione tra API diverse, perché il nome di un `Api` non ha punti.

### 2.5 `EnvoyProxy`: di chi è e che cosa può cambiare

Si aggancia al `Gateway` (`spec.infrastructure.parametersRef`) o alla `GatewayClass` ([doc] [Customize EnvoyProxy](https://gateway.envoyproxy.io/v1.10/tasks/operations/customize-envoyproxy/)). È dell'amministratore del Gateway; oggi il driver non la scrive e non la legge.

| Campo | Effetto sulle serie di Varco |
|---|---|
| nessun `EnvoyProxy` | Prometheus acceso ([codice] [bootstrap.go#L271](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/bootstrap/bootstrap.go#L271)) |
| `telemetry.metrics.prometheus.disable: true` | nessuna metrica [doc] |
| `telemetry.metrics.matches` | è un elenco di ciò che **resta**: può togliere le serie che servono [doc] |
| `telemetry.metrics.clusterStatName` | cambia `envoy_cluster_name` [doc] |
| `mergeBackends` | le rotte con lo stesso Backend condividono un cluster: `rule/0` perde la serie per rotta ([doc] [envoyproxy_types.go#L99-L114](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoyproxy_types.go#L99-L114)). Un servizio di `extAuth` non si fonde mai |
| `mergeGateways` | i pod portano l'etichetta della classe al posto di quelle del Gateway ([codice] [translator.go#L886-L892](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/translator.go#L886-L892)) |

### 2.6 Raccolta e nome del Gateway

- Porta 19001, nome `metrics`, percorso `/stats/prometheus`; il pod ha le annotazioni `prometheus.io/scrape`, `port`, `path` ([codice] [resource_provider.go#L805-L811](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/infrastructure/kubernetes/proxy/resource_provider.go#L805-L811)). Con il Prometheus Operator c'è un `PodMonitor` di esempio ([doc] [Proxy Metrics](https://gateway.envoyproxy.io/v1.10/tasks/observability/proxy-metric/)).
- Il pod ha le etichette `gateway.envoyproxy.io/owning-gateway-namespace` e `gateway.envoyproxy.io/owning-gateway-name` ([codice] [translator.go#L40-L47](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/translator.go#L40-L47)). Se Prometheus le copia diventano `gateway_envoyproxy_io_owning_gateway_name` e `…_namespace`: le usano le prove di Envoy Gateway ([backend_health_check.go#L77](https://github.com/envoyproxy/gateway/blob/v1.10.1/test/e2e/tests/backend_health_check.go#L77)).
- Il `PodMonitor` di esempio non ha `podTargetLabels` ([codice] [pod-monitor.yaml](https://github.com/envoyproxy/gateway/blob/v1.10.1/examples/kubernetes/metric/pod-monitor.yaml)): senza aggiungerlo quei label mancano [dedotto].

Per i numeri di un'API il Gateway non serve: il nome del cluster contiene già namespace e rotta. Varco lo usa solo per dire «nessuna richiesta» invece di «nessuna metrica». Al suo posto può valere `envoy_cluster_membership_total` del cluster della rotta, che non è tra le statistiche create solo al primo uso (lo sono quelle di traffico: [doc] [bootstrap.proto](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/config/bootstrap/v3/bootstrap.proto#L126-L137)) [dedotto].

## 3. Confronto con `internal/driver/agentgateway`

| Numero | agentgateway 1.8.1 | Envoy Gateway 1.10.1 |
|---|---|---|
| Richieste (senza i rifiuti di Chiave) | `agentgateway_requests_total`, `reason` diverso da `APIKeyAuth` | Protetta: `ext_authz_ok` su `rule/1`. Pubblica: `upstream_rq_completed` su `rule/0`, **senza i 429** |
| Errori del Backend | `Upstream` con 5xx, più `UpstreamFailure`, `NoHealthyBackend`, `Timeout` | `upstream_rq_xx` classe 5 su `rule/0`, **senza il caso di nessun endpoint** |
| Rifiuti senza Chiave | `APIKeyAuth` | `ext_authz_denied` su `rule/1` |
| Rifiuti del limite | `RateLimit` | Non c'è per API; stima solo per le Protette |
| Latenza | istogramma in **secondi**, `reason="Upstream"` | `upstream_rq_time` in **millisecondi**, su `rule/0` |
| Verificatore che non risponde, cancello | non esiste | `ext_authz_error`, e 503 su `rule/1` |
| Rotta | label `route="<ns>/<rotta>"` | dentro `envoy_cluster_name`, con la regola; storpiata con `.2` |
| Gateway | label `gateway="<ns>/<nome>"` | solo dalle etichette del pod, in due label |

`TrafficMetrics` prevede un solo contatore, un `reason`, secondi e `<ns>/<rotta>`. Serve un confine diverso, per esempio il driver che dà un'espressione PromQL per ogni numero. Anche la dashboard del chart usa solo i nomi di agentgateway.

In più, il cluster `securitypolicy/<ns>/<rotta>-auth/extauth/0` ([codice] [ext_service.go#L188-L196](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/ext_service.go#L188-L196)) ha un suo `upstream_rq_time`: la **latenza del Verificatore per API**, oggi mai misurata [dedotto].

## 4. Opzioni

**Il nome `.2`**

- A. Cambiare il secondo nome della rotta in uno senza punto che nessun `Api` possa avere, per esempio con un altro prefisso. Interrogazioni semplici; tocca il nucleo, vale per entrambi i driver e va gestito chi ha già rotte `.2`.
- B. Interrogare anche `envoy_cluster_2_rule_<n>_…`. Non tocca il nucleo; il doppio delle interrogazioni (una sola espressione regolare sul nome fa collidere le serie in `increase`), e dipende da un effetto collaterale di Envoy.
- C. Contare solo il primo nome. Da scartare: dopo un cambio di indirizzo il traffico sembrerebbe finito.

**I 429**

- A. Dichiararli «non misurati» con Envoy Gateway. Onesto; resta una differenza, e le richieste di un'API Pubblica escludono i 429.
- B. Stimarli: `ext_authz_ok(rule/1) − upstream_rq_completed(rule/0)`. Solo API Protette; dentro finiscono anche le chiamate interrotte dal chiamante e i 503 senza endpoint.
- C. Averli dal limite globale, se si adotta il contatore condiviso. Precisi, ma solo per chi installa il servizio di limite e il suo database.
- D. Ricavarli dai log di accesso, che hanno il dettaglio `local_rate_limited`. Precisi per ogni API, ma chiedono una configurazione in `EnvoyProxy`, che è di altri, e qualcosa che trasformi i log in contatori.
- E. `EnvoyPatchPolicy` per dare un prefisso a ogni rotta. Spenta di default ([doc] [guida](https://gateway.envoyproxy.io/v1.10/tasks/extensibility/envoy-patch-policy/)), e Varco la tratta come conflitto.

**Il Gateway**

- A. Non chiederlo: usare `envoy_cluster_membership_total` della rotta. Nessun requisito in più.
- B. Chiedere `podTargetLabels` nella documentazione. Uguale ad agentgateway, ma un passo in più che, se manca, non si nota.

**Raccomandazione (non una decisione):** nome A, 429 A con C quando c'è il limite condiviso, Gateway A. Varco non dovrebbe scrivere `EnvoyProxy`: basta documentare i campi del §2.5 che tolgono i numeri. La stima B dei 429 solo se la prova la mostra affidabile.

## 5. Che cosa può dire solo un cluster

Preparazione: `IMPLEMENTATION=envoy-gateway dev/cluster/up.sh`, poi il chart di Varco con il driver `envoy-gateway` (`up.sh` prepara solo il cluster), una replica del proxy, nessun `EnvoyProxy`. Tre API con percorsi propri: Protetta con limite di 5 al minuto, Protetta senza limite, Pubblica con lo stesso limite. Prima e dopo ogni passo:

```sh
POD=$(kubectl -n envoy-gateway-system get pod -l app.kubernetes.io/component=proxy -o name | head -1)
kubectl -n envoy-gateway-system port-forward "$POD" 19001:19001 &
curl -s localhost:19001/stats/prometheus |
  grep -E '^envoy_(cluster_(2_rule_[01]_)?(upstream_rq|ext_authz|membership_total)|http_local_rate_limit)' | grep -v _bucket
```

| # | Prova | Atteso | Se è diverso |
|---|---|---|---|
| 1 | 20 richieste senza Chiave, 10 con una valida (API senza limite) | `ext_authz_denied` +20 e `ext_authz_ok` +10 su `rule/1`; 200 +10 su `rule/0`; più le prove di Varco | cade il §2.2 |
| 2 | Il Backend risponde da sé 401, 429 e 503, con Chiave valida | tutto su `rule/0`, `rule/1` cresce solo in `ok` | i rifiuti non si distinguono |
| 3 | 20 richieste con Chiave all'API con limite, 20 alla Pubblica | `envoy_http_local_rate_limit_enforced` sale di 30; nessun 429 su `rule/0`; per la Protetta `ok − completed` = 15 | se il 429 è su un cluster ha ragione la documentazione, e il problema sparisce |
| 4 | Verificatore a 0 repliche, richieste con Chiave valida, prima e dopo che la policy sia rifiutata | prima `ext_authz_error`, poi nessuna serie | |
| 5 | Backend a 0 repliche | 503 al chiamante, nessun 503 su `rule/0`, `ok` cresce | gli errori del Backend sarebbero completi |
| 6 | Cambio di percorso con traffico continuo, poi letture durante e dopo | compaiono `envoy_cluster_2_rule_0_upstream_rq` e simili | l'opzione A sul nome non serve |
| 7 | API appena esposta, mai chiamata | c'è `envoy_cluster_membership_total` | il Gateway va riconosciuto dalle etichette |
| 8 | Prometheus con il `PodMonitor` di esempio, poi con `podTargetLabels` | `gateway_envoyproxy_io_owning_gateway_name` solo nel secondo caso | |
| 9 | `EnvoyProxy` con `mergeBackends: {}`, due API sullo stesso Service | spariscono le serie di `rule/0` | |
| 10 | Backend con ritardo di 200 ms, 100 richieste | p50 di `upstream_rq_time` tra 100 e 250 ms; `upstream_rq_time` di `securitypolicy/…` dà il Verificatore | |

Non cercato: il numero di serie con molte API, e se i contatori sopravvivono a una modifica del cluster (cambio di Backend) senza ripartire da zero.
