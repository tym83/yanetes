# Яnetes — передача проекта

[English version](HANDOFF.md)

Состояние на 2026-11-01. Здесь описаны устройство проекта, стенд, сборка,
проверки, текущие результаты и следующий шаг. Источник истины — репозиторий:
если код расходится с этим документом, документ устарел.

## 1. Что это

**Яnetes** (ASCII: `yanetes`, Go-модуль `github.com/tym83/yanetes`) —
«Kubernetes без Kubernetes»: собственные API-сервер, контроллеры и
планировщик на открытом стеке Яндекса, апстримная реализация узлов.

| Слой | Реализация | Где |
|---|---|---|
| API-сервер | **yapi**, C++20, userver 3.3-rc | `yapi/` |
| Хранилище | **YDB**, напрямую, без etcd | `yapi/src/store.*` |
| Контроллеры | **nanny**, Go, client-go | `pkg/nanny/`, `cmd/nanny/` |
| Планировщик | **yplanner**, Go | `pkg/yplanner/`, `cmd/yplanner/` |
| Узлы | kubelet, kube-proxy, containerd, flannel, CoreDNS | `hack/workshop/`, `deploy/addons/` |

Это сатира, реализованная всерьёз: компания переписывает всё сама, а результат
проверяется тестами апстрима. Исследование стека и контекста — в `research/`,
первоначальный дизайн — в `docs/design.ru.md`; часть сатирических надстроек
из дизайна ещё не реализована. Локальный журнал на русском — `SESSION_LOG.md`
в корне, он исключён из Git.

Подтверждён полный conformance **462/462** для Kubernetes v1.37.1 с RBAC,
включая повторный прогон после оптимизаций на `73d175d` (§5). На control
plane из 4 vCPU уже проверены **30 001 узел KWOK** (§6).

## 2. Архитектура

### yapi

Один сервис userver; компоненты регистрируются в `yapi/src/main.cpp`.

- `store.*`: таблицы YDB `objects`, `revisions`, `events`, `compactions`.
  Групповая запись до 256 изменений в транзакции, отдельный счётчик ревизий
  для каждого ресурса. Списки читаются порциями по 1000 строк в одной
  snapshot-транзакции. Между циклами компакции выдерживается пауза 150 секунд;
  физическая очистка после истечения ревизий ограничена порциями по 1000 ключей
  и 30 секундами за цикл.
- `watch.*`: кэш всех объектов каждого ресурса и последних 100 000 событий.
  Событие хранит предыдущую версию объекта (`WatchEvent::prev`). Кэш обслуживает
  watch, догнавшие хранилище списки и чтения admission через
  `Store::ListInformed/GetInformed`.
- `auth.*`: статические токены, JWT ServiceAccount с RS256, TokenRequest,
  TokenReview, OIDC discovery.
- `rbac.*`: авторизация, агрегация ролей и восстановление стандартных политик
  из `yapi/bootstrap/rbac/*.yaml`. `system:masters` обходит проверки;
  `system:nodes` получает роль `system:node`. Impersonation — в `api.cpp`.
- `services.*`: выдача ClusterIP через объекты IPAddress и учёт NodePort.
- `crds.*`, `schema.*`, `openapi.*`: CRD, структурные схемы, удаление неизвестных
  полей, значения по умолчанию, версии и преобразования, scale/status,
  колонки вывода, OpenAPI v2/v3.
- `webhooks.*`: admission и conversion webhooks. Соединения идут к готовому
  endpoint сервиса через `routing.*`.
- `policies.*`, `cel.*`: ValidatingAdmissionPolicy, MutatingAdmissionPolicy,
  собственные парсер, проверка типов и вычислитель CEL. Тесты — `cel_test.cpp`.
- `aggregator.*`: APIService, проксирование с front-proxy сертификатом,
  discovery удалённых групп, условия доступности и ConfigMap
  `kube-system/extension-apiserver-authentication`.
- `proto.*`: преобразование между JSON и protobuf по апстримным
  `generated.proto` и подсказкам `hack/protohints`. Ответы, списки, Status и
  watch поддерживают protobuf. Закодированные объекты кэшируются по UID,
  resourceVersion и типу; списки собираются из байтов отдельных объектов.
  `hack/protocheck` сравнивает JSON и protobuf и проверяет специальные формы.
- `api.*`: маршрутизация, discovery, CRUD, merge/JSON/strategic/SSA patch,
  watch, проверка полей, таблицы, подресурсы, admission и представления версий.
  `kubelet.*` обеспечивает proxy, exec, attach, port-forward и logs.

### nanny

Контроллеры namespace с упорядоченным удалением, ServiceAccount и root CA,
GC с metadata informers, foreground/orphan и разрывом циклов, ReplicaSet,
ReplicationController, Deployment с пропорциональным масштабированием,
StatefulSet, DaemonSet, ControllerRevision, Job, CronJob, EndpointSlice,
Endpoints и mirroring, node IPAM и lifecycle, NoExecute eviction, pod GC,
ResourceQuota, PDB и TTL-after-finished. Job поддерживает индексы, success
policy, backoff по индексу и pod failure policy. Файлы — в `pkg/nanny/`.

### yplanner

Фильтры taints, node affinity/selector, ресурсов, host ports и pod affinity,
оценка least-allocated, вытеснение (`preempt.go`), кэш состояния узлов по
informers (`cache.go`), выборка узлов и асинхронный bind.

## 3. Стенд

Всё тяжёлое выполняется в тенанте Cozystack-кластера workshop на Hetzner:
три сервера с 96-ядерными AMD EPYC Genoa и 128 GiB памяти. Ноутбук служит
для редактирования и управления.

- Внешний kubeconfig: `~/workshop.txt`, контекст `admin@workshop`.
  Обёртка kubectl — `hack/dev/k.sh`. В манифестах namespace `tenant-yanetes`,
  квота тенанта 100 CPU / 128 GiB.
- Pod `builder`: контейнер `cxx` собирает yapi, контейнер `go` — Go-программы,
  запускает e2e и KWOK. Общий диск `/work`: `src`, `build/yapi`, `bin`,
  `e2e`, `proto`, `openapi`, `run`, `perf`, `bench`. Kubeconfig самого Яnetes —
  `/work/run/admin.conf`, контекст `ya`; PKI и токены также лежат в `run`.
  Подготовка исходников и инструментов — `hack/dev/prepare-builder.sh`.
- Pod `ydb`: local-ydb, 8 CPU / 16 GiB, реплицируемый DRBD-том 100 GiB.
  Уровень лога в `/ydb_data/cluster/kikimr_configs/config.yaml` снижен до 3.
- VM KubeVirt через Cozystack `VMInstance`, Ubuntu 24.04, 4 vCPU / 8 GiB:
  `yx-1` — control plane и узел с taint
  `node-role.kubernetes.io/control-plane:NoSchedule`; `yx-2` и `yx-3` —
  рабочие узлы; `yx-bench` — апстримный control plane для сравнения.
  Рядом с ним работает pod `etcd` с теми же лимитами и типом тома, что у YDB.
- SSH: `KUBECONFIG=~/workshop.txt virtctl --context admin@workshop
  -n tenant-yandexnetes ssh ubuntu@vmi/vm-instance-yx-1`.

Работающий стенд ещё использует **`tenant-yandexnetes`**, `/opt/yandexnetes`
и `/etc/yandexnetes`. Для доступа передавать `NS=tenant-yandexnetes`.
Это меняет только namespace: systemd units продолжают использовать старые
пути. До согласованной миграции control plane и конфигураций узлов обновлять
существующую установку старой версией скрипта:

```sh
git show 4517a8d:hack/workshop/control-plane.sh > /tmp/yanetes-legacy-deploy.sh
NS=tenant-yandexnetes bash /tmp/yanetes-legacy-deploy.sh yx-1 restart
```

Текущие скрипты устанавливают `/opt/yanetes` и `/etc/yanetes`; режим `restart`
сам по себе не переносит старые units.

## 4. Сборка, деплой, проверки

Для новой установки:

```sh
hack/dev/build.sh
hack/workshop/control-plane.sh yx-1 restart
hack/workshop/control-plane.sh yx-1
```

Для действующего стенда к сборке добавить `NS=tenant-yandexnetes`, а деплой
выполнять командой из §3. Сборка запускает C++ unit-тесты и `go test ./...`,
останавливается при ошибках и пересоздаёт protobuf-подсказки по четырём
апстримным staging-каталогам. Их первоначальную подготовку выполняет
`hack/dev/prepare-builder.sh`.

Деплой упаковывает бинарники, библиотеки из `ldd`, protobuf-схемы, OpenAPI и
начальные RBAC-политики. VM скачивает релиз с builder через порт 8099,
распаковывает в новый каталог и атомарно переключает ссылку `current`.
Перезапись библиотек работающего процесса уже вызывала SIGBUS.

Дополнительная проверка в контейнере go, из `/work/src`:
`go run ./hack/protocheck /work/run/admin.conf`. Она сравнивает списки и watch,
проверяет ephemeral containers и identity extras в обоих направлениях
JSON/protobuf; собственные тестовые объекты удаляются.

Conformance запускается в контейнере go. Скрипты `hack/dev/e2e.sh` и
`hack/dev/fails.sh` копируются в `/work/e2e.sh` и `/work/e2e/fails.sh`:

```sh
NODES=8 sh /work/e2e.sh r20
NODES=1 sh /work/e2e.sh s20 '\[Conformance\].*\[Serial\]|\[Serial\].*\[Conformance\]' 'NONE'
sh /work/e2e/fails.sh r20
```

Параллельный набор содержит 433 теста, serial — 29, включая disruptive.
**Не перезапускать yapi во время прогона.** Перед новым прогоном удалять
остатки остановленных тестов: namespaces, CRD, webhook configurations,
APIServices, IngressClasses, фиктивные узлы. Остаточные webhooks уже ломали
посторонние тесты.

## 5. Conformance

- Первый чистый полный прогон: **r15 + s8, 462/462**, 2026-10-31,
  `ac63964`, три узла, RBAC включён.
- **r16 + s9: 427/433 + 29/29**, 2026-11-01. Упали два теста ephemeral
  containers, credential extras ServiceAccount, OIDC discovery, sample
  API server и продолжение списка после компакции.
- Исправления: `2bb484c` — встроенные поля protobuf без `name=` и строковые
  списки ExtraValue; `963cb03` — отдельная логическая компакция и физическое
  удаление порциями по 1000; `73d175d` — не более 30 секунд очистки за цикл.
  В изолированных таблицах YDB проверены порции 1000/1000/500/0 и сохранение
  более нового события. Устаревший endpoint `default/kubernetes` исправлен
  с builder:6444 на yx-1:6443. **f91: 6/6**, `protocheck`: **0 ошибок**
  вместо четырёх до исправлений, C++: **17/17**, `go test ./...`: успешно.
- Последний чистый полный прогон на `73d175d`, 2026-11-01:
  **r17 433/433 + s10 29/29 = 462/462**, RBAC включён, три узла.
  Длительность наборов: 13 мин 35 с и 16 мин 28 с. Оба кода завершения — 0;
  JUnit подтверждает 462 разных conformance-теста. Хеши бинарников совпадают
  между наборами и с развёрнутым yapi; его PID и время запуска не менялись.
  После прогона все узлы Ready, тестовых namespaces и кластерных остатков нет.
  Супервизор — `/work/e2e/full7.sh`, вывод — `/work/e2e/full7.out`.
  Каждый набор сохраняет коммит и хеши бинарников в `build.txt`, код
  завершения — в `exit-code`. Этот прогон включает оптимизации и кэш
  закодированных объектов, которых не было в первом успешном прогоне.
- Известные нестабильные тесты под нагрузкой: lifecycle узла (зависание
  Update и оставшийся фиктивный узел), изредка rollback DaemonSet.
- За пределами conformance намеренно не поддержаны VAP `can restrict access
  by-node` (нужен графовый node authorizer апстрима) и TLS для gRPC-проб
  с alpha feature gate.

## 6. Производительность

Инструменты: `hack/perf` создаёт узлы и поды, измеряет списки;
`/work/perf/all.yaml` содержит KWOK stages и `nodeLeaseParallelism: 256`;
`hack/bench/run.sh KUBECONFIG TAG` выполняет одинаковый сценарий для обоих
серверов и пишет `/work/bench/TAG.txt`.

Одинаковое железо: control plane 4 vCPU, хранилище 8 CPU на реплицируемом
томе, одинаковый KWOK, 30 001 узел.

| Сценарий | kube-apiserver + etcd | Яnetes |
|---|---|---|
| Регистрация 30 001 узла | 14,0 с; 2148/с; p99 365 мс | 5,9 с; 5054/с; p99 66 мс |
| Все узлы Ready | 78 с | 53 с |
| Возраст heartbeat, p99, предел 40 с | 32 с | 3 с |
| Создание 10 000 подов | 14,2 с; 703/с; p99 1,07 с | 7,7 с; 1294/с; p99 289 мс |
| 10 000 подов до Running | 266 с | 69 с |
| GET nodes в JSON, 30 001 узел | 1,5 с; 106 МБ с managedFields | 1,0 с; 59 МБ |
| Списки nodes+pods, клиент просит protobuf | 3,0 с | 4,0 с до поддержки ответов protobuf; перемерить |
| kubectl get nodes, таблица | 12,4 с | 11,0 с |
| CPU в установившемся режиме | около 4,35 ядра | около 4,4 ядра |

## 7. Важные уроки

- YDB возвращает не более 1000 строк запроса, стандартный клиентский
  таймаут — 1 секунда. Большие списки требуют пагинации и большего таймаута.
- local-ydb на NOTICE записал 24 ГБ логов на том данных, после чего PDisk
  завис на I/O. `YDB_DEFAULT_LOG_LEVEL` не меняет готовую конфигурацию.
- Ревизии раздельные по ресурсам: компакция сдвигает ревизию простаивающего
  ресурса, чтобы новый список не получал уже скомпактированную ревизию.
- Большой DELETE событий превысил транзакционный буфер YDB 64 MiB и
  остановил компакцию остальных ресурсов. Теперь сначала истекают ревизии,
  затем выполняется ограниченная физическая очистка через
  [DELETE ... ON](https://ydb.tech/docs/en/yql/reference/syntax/delete).
  До исправления
  накопилось около 44 млн событий.
- Update создаёт объект только для ресурсов, где это разрешает стратегия
  апстрима: leases, endpoints, events, limitranges, services, runtimeclasses,
  RBAC. В остальных случаях устаревший объект должен дать NotFound.
- В protobuf нет всей семантики JSON: нужны подсказки о pointer/zero,
  встроенных структурах и переименованных полях. Генерировать по staging,
  не через `go list`. Теги могут не содержать `name=`; ExtraValue — список
  строк в JSON и сообщение с полем `items` в protobuf.
- Второй yapi на той же YDB переписывает bootstrap сервиса `kubernetes`.
  Для отдельного сервера нужна отдельная БД. `protocheck` следует направлять
  в основной сервер; старый endpoint builder:6444 сломал OIDC и агрегатор.
- Webhooks подключаются к endpoint, так как kube-proxy не сразу видит новый
  сервис. Асинхронный DNS userver игнорирует `connect_to`; используется
  getaddrinfo.
- Стандартные четыре параллельных обновления lease в KWOK не обслуживают
  30 000 узлов; нужно 256.
- `kubectl auth can-i --as` требует impersonation, иначе отвечает за самого
  вызывающего пользователя.

## 8. Дальше по порядку

1. Повторить одинаковые бенчмарки на обоих серверах; yx-bench и etcd готовы.
2. Увеличить yx-1 до 16–32 vCPU, цель — более 100 000 узлов KWOK. Следить
   за памятью двух кэшей и CPU nanny: lifecycle узлов занимал 1,7 ядра на 30k.
3. Реализовать `managedFields` и владение полями SSA.
4. Переименование исходников и оба README уже готовы (`ec310d0`); стенд
   остаётся на старых путях. Показать владельцу README до публикации
   `github.com/tym83/yanetes`. Пока репозиторий частный, ветка `feat/skeleton`.
5. Выборочно добавить сатирические надстройки из дизайна; подписка «Плюс»
   отменена владельцем.
6. Статья на русском для Habr с измерениями.
7. Porto через portoshim; риск — привязка к библиотекам Kubernetes 1.26.

## 9. Правила проекта

- Имя **Яnetes**, ASCII `yanetes` в модуле, путях и namespaces. Не использовать
  логотипы и брендинг Яндекса; README прямо объясняет отсутствие аффилированности
  и сатирический характер проекта.
- Код, комментарии, коммиты, PR и основные документы — на английском;
  документы получают копию `.ru.md`, статья — на русском.
- Работать в feature-ветках, не в main. Каждый коммит — с `--signoff` и
  ровно одним trailer `Assisted-by: LLM`; других указаний на участие ИИ
  не добавлять. Semantic commit messages объясняют причину изменения.
  Личный репозиторий владельца `tym83/*`: PR готовы к ревью, не draft;
  слияние после зелёного CI.
- Следовать окружающему стилю; комментарии объясняют причины полными
  предложениями.
- Тяжёлые задачи — только в workshop. Для kubectl явно указывать kubeconfig
  и context.
- Не удалять чужие данные. Остатки тестовых прогонов на стенде можно удалять.
