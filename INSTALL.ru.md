# Установка Яnetes

[English version](INSTALL.md)

Яnetes — это Kubernetes, в котором API-сервер, контроллеры и скедулер написаны с нуля: API-сервер на C++, и объекты он хранит в YDB, остальное на Go. На нодах работают обычные kubelet и containerd. Это исследовательский прототип. Добавить его в уже работающий кластер нельзя: каждый способ с этой страницы создаёт рядом новый кластер.

## Что вы получите

| Приложение | Что оно даёт | Cozystack | Любой Kubernetes | Свой компьютер |
| --- | --- | --- | --- | --- |
| Яnetes | Control plane в одном поде с kubeconfig, а при желании и рабочие ноды на виртуальных машинах | да | да, с Helm; для рабочих нод нужен KubeVirt | да, в kind, без рабочих нод |
| Яnetes Handbook | Документация в виде сайта, на английском языке | да | да, с Helm | да, в kind |
| Яnetes Lab | Пять упражнений в браузере, на английском языке | да | да, с Helm | да, в kind |
| Яnetes Workbench | Все три приложения одним заказом | да | нет, ему нужны Flux и каталог Cozystack; установите чарты | нет |
| `ya` | Клиент для сервисов неймспейсов | нет, это программа | нет, это программа | да, в Linux и macOS |

**В кластере без рабочих нод поды не запускаются.** Он принимает деплойменты, создаёт их поды и оставляет их в состоянии `Pending`. Этого хватает, чтобы попробовать API, контроллеры и скедулер. Чтобы что-нибудь запустить, закажите рабочие ноды.

Для control plane нужна нода с процессором amd64, потому что для других его образа нет. Справочник и упражнения работают и на arm64.

## В Cozystack

[Cozystack](https://cozystack.io) — платформа для построения облаков. Администратор подключает к ней каталоги приложений, а тенанты заказывают приложения оттуда.

### Что понадобится

- Cozystack 1.7.1 или новее: более ранние версии не умеют подключать каталог таким способом.
- Чтобы подключить каталог, нужен kubeconfig администратора платформы. Чтобы заказывать из него, нужен kubeconfig тенанта или роль `super-admin` в нём. Роли `admin` доступны только приложения из состава Cozystack.
- Для control plane в квоте тенанта должно быть 230m CPU и 880 МиБ памяти в запросах и 2,75 CPU и 3 ГиБ в пределах. Справочнику и упражнениям нужно по 16 МиБ.
- Для рабочих нод нужна виртуализация: Cozystack должен быть установлен вместе с KubeVirt, как это и делается по умолчанию. Если ничего не менять, каждая нода занимает 2 vCPU, 2 ГиБ памяти и до 20 ГиБ на диске. Ноды скачивают containerd, kubelet и flannel с GitHub и dl.k8s.io, поэтому им нужен доступ в интернет.

### Где взять cozypkg и flux

Нужны `cozypkg`, программа для работы с пакетами Cozystack, и `flux`, с помощью которой `cozypkg` скачивает каталог. Возьмите `cozypkg` из последнего релиза Cozystack, даже если ваша платформа старее. Эти команды устанавливают обе программы в `~/.local/bin`.

Linux (для компьютера с процессором ARM укажите `ARCH=arm64`):

```bash
ARCH=amd64
mkdir -p ~/.local/bin && cd "$(mktemp -d)"
curl -fsSLO https://github.com/cozystack/cozystack/releases/download/v1.8.1/cozypkg-linux-$ARCH.tar.gz
curl -fsSLO https://github.com/cozystack/cozystack/releases/download/v1.8.1/cozypkg-checksums.txt
sha256sum --check --ignore-missing cozypkg-checksums.txt
tar -xzf cozypkg-linux-$ARCH.tar.gz -C ~/.local/bin cozypkg
curl -fsSLO https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_linux_$ARCH.tar.gz
curl -fsSLO https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_checksums.txt
sha256sum --check --ignore-missing flux_2.10.2_checksums.txt
tar -xzf flux_2.10.2_linux_$ARCH.tar.gz -C ~/.local/bin flux
cd - && export PATH="$HOME/.local/bin:$PATH"
```

macOS (для Mac с процессором Intel укажите `ARCH=amd64`):

```bash
ARCH=arm64
mkdir -p ~/.local/bin && cd "$(mktemp -d)"
curl -fsSLO https://github.com/cozystack/cozystack/releases/download/v1.8.1/cozypkg-darwin-$ARCH.tar.gz
curl -fsSLO https://github.com/cozystack/cozystack/releases/download/v1.8.1/cozypkg-checksums.txt
shasum -a 256 --check --ignore-missing cozypkg-checksums.txt
tar -xzf cozypkg-darwin-$ARCH.tar.gz -C ~/.local/bin cozypkg
curl -fsSLO https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_darwin_$ARCH.tar.gz
curl -fsSLO https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_checksums.txt
shasum -a 256 --check --ignore-missing flux_2.10.2_checksums.txt
tar -xzf flux_2.10.2_darwin_$ARCH.tar.gz -C ~/.local/bin flux
cd - && export PATH="$HOME/.local/bin:$PATH"
```

Каждая проверка должна напечатать `OK`. После этого `cozypkg --version` выводит `cozypkg version v1.8.1`, а `flux --version` — `flux version 2.10.2`.

### Подключить каталог (администратору)

Это делается один раз для всей платформы, с kubeconfig её администратора:

```bash
cozypkg tap oci://ghcr.io/tym83/yanetes/catalog:v0.1.0
```

Теперь платформа знает о каталоге, но тенанты его ещё не видят. Приложения становятся им доступны, когда создан `Package`:

```bash
kubectl apply -f - <<EOF
apiVersion: cozystack.io/v1alpha1
kind: Package
metadata:
  name: yanetes.apps
spec:
  variant: default
EOF
kubectl wait package/yanetes.apps --for=condition=Ready --timeout=5m
```

После этого API-сервер Cozystack перезапускается, чтобы узнать о новых видах объектов. Это занимает до трёх минут. Дождитесь, пока новые виды появятся в списке и перезапуск закончится:

```bash
until kubectl api-resources --api-group=apps.cozystack.io 2>/dev/null | grep yanetes; do sleep 5; done
kubectl -n cozy-system rollout status deployment/cozystack-api
```

**Не отвечайте на вопросы `cozypkg add` нажатием Enter.** Команда `tap` в конце предлагает выполнить `cozypkg add yanetes.apps`, которая создаёт такой же `Package`. В версии 1.8.1 она может сначала спросить о варианте пакетов платформы, которые каталогу не нужны, например `cozystack.keycloak`, и по нажатию Enter установит их. Если вы увидели такой вопрос, нажмите Ctrl-C: пока вы не ответили на последний, ничего не создаётся. Затем воспользуйтесь манифестом.

Команда `tap` проверяет подпись, только если указать, чьей она должна быть, флагами `--certificate-identity` и `--certificate-oidc-issuer`. Каталог подписывает workflow, который его собрал, и до подключения подпись можно проверить программой [cosign](https://docs.sigstore.dev/cosign/system_config/installation/):

```bash
cosign verify ghcr.io/tym83/yanetes/catalog:v0.1.0 \
  --certificate-identity https://github.com/tym83/yanetes/.github/workflows/publish.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

### Заказать приложения (тенанту)

Откройте в панели каталог своего тенанта и выберите Yanetes. То же самое манифестами, для тенанта с именем `example`:

```bash
kubectl apply -f - <<EOF
apiVersion: apps.cozystack.io/v1alpha1
kind: Yanetes
metadata:
  name: demo
  namespace: tenant-example
spec:
  external: true
  workers:
    replicas: 0
---
apiVersion: apps.cozystack.io/v1alpha1
kind: YanetesHandbook
metadata:
  name: demo
  namespace: tenant-example
spec: {}
---
apiVersion: apps.cozystack.io/v1alpha1
kind: YanetesLab
metadata:
  name: demo
  namespace: tenant-example
spec: {}
EOF
kubectl -n tenant-example get yaneteses,yaneteshandbooks,yaneteslabs
```

В `workers.replicas` указывается число машин, и позже его можно изменить. Когда вы добавляете первые рабочие ноды или убираете последние, под control plane создаётся заново; при других изменениях этого не происходит. После того как вы уменьшили число машин, удалите из заказанного кластера ноды, которых больше нет, начиная с наибольшего номера: `kubectl delete node yanetes-demo-worker-1`.

**Если не задать `storageClass`, объекты кластера пропадут, когда под control plane будет создан заново**, например при изменении параметров. Если содержимое кластера вам важно, укажите в `storageClass` класс хранения платформы до того, как создадите кластер.

### Пользоваться кластером

Kubeconfig лежит в секрете `yanetes-<name>-admin-kubeconfig`:

```bash
kubectl -n tenant-example get tenantsecret yanetes-demo-admin-kubeconfig \
  -o go-template='{{index .data "admin.svc" | base64decode}}' > yanetes.kubeconfig
```

Адрес в этом файле работает только внутри Cozystack. Благодаря параметру `external: true` у API есть и внешний адрес. Запишите его в файл:

```bash
IP=$(kubectl -n tenant-example get service yanetes-demo -o jsonpath='{.status.loadBalancer.ingress[0].ip}')
kubectl --kubeconfig yanetes.kubeconfig config set-cluster yanetes \
  --server "https://$IP:6443" --tls-server-name yanetes-demo.tenant-example.svc
kubectl --kubeconfig yanetes.kubeconfig get namespaces
```

### Открыть справочник и упражнения

Дайте сайту собственное имя, которое указывает на ingress вашего тенанта. Какие имена на него указывают, знает администратор:

```bash
kubectl -n tenant-example patch yaneteslabs demo --type merge -p '{"spec":{"host":"lab.example.org"}}'
```

После этого сайт открывается по адресу `https://lab.example.org`. Без имени посмотреть его может только администратор платформы, потому что ролям тенанта перенаправлять порты не разрешено:

```bash
kubectl -n tenant-example port-forward service/yanetes-lab-demo 8080:80
```

Упражнения открываются по адресу <http://localhost:8080/labs/>. Service справочника называется `yanetes-handbook-demo`.

### Удалить

Сначала тенанты удаляют свои заказы:

```bash
kubectl -n tenant-example delete yaneteses demo
kubectl -n tenant-example delete yaneteshandbooks demo
kubectl -n tenant-example delete yaneteslabs demo
```

Затем администратор удаляет пакет и отключает каталог. Команда `cozypkg del` попросит подтверждения:

```bash
cozypkg del yanetes.apps
cozypkg untap yanetes.apps
```

Вместе с заказом Yanetes удаляется всё, что хранилось в этом кластере, и его машины. Если удалить пакет, пока заказы существуют, они продолжат работать, но увидеть или удалить их через `apps.cozystack.io` будет уже нельзя.

## В любом Kubernetes

Понадобятся `kubectl`, [Helm](https://helm.sh/docs/intro/install/) 3.8 или новее и кластер версии 1.29 или новее, в котором есть нода с процессором amd64. Cozystack и Flux не нужны.

### Создать control plane

```bash
helm install demo oci://ghcr.io/tym83/yanetes/charts/yanetes --version 0.1.0 \
  --namespace yanetes --create-namespace
kubectl -n yanetes rollout status deployment/demo
kubectl -n yanetes port-forward service/demo 6443:6443
```

Control plane готов примерно через полминуты после того, как скачались образы. Последнюю команду не останавливайте. В другом терминале достаньте kubeconfig из секрета и укажите в нём перенаправленный порт:

```bash
kubectl -n yanetes get secret demo-admin-kubeconfig \
  -o go-template='{{index .data "admin.svc" | base64decode}}' > yanetes.kubeconfig
kubectl --kubeconfig yanetes.kubeconfig config set-cluster yanetes --server https://localhost:6443
kubectl --kubeconfig yanetes.kubeconfig version
kubectl --kubeconfig yanetes.kubeconfig create deployment web --image=nginx --replicas=2
kubectl --kubeconfig yanetes.kubeconfig get pods
```

```text
NAME                  READY   STATUS    RESTARTS   AGE
web-65f6444fd-m4wpf   0/1     Pending   0          3s
web-65f6444fd-szdgr   0/1     Pending   0          3s
```

Сервер называет себя `v1.37.1+ya`. nanny создала поды, а yplanner не нашёл для них ноды.

Чтобы объекты сохранялись, когда под создаётся заново, добавьте `--set storageClass=<класс хранения вашего кластера>`. Чтобы обращаться к API снаружи без перенаправления портов, добавьте `--set external=true`: тогда будет создан Service типа `LoadBalancer`.

### Добавить рабочие ноды

Рабочие ноды — это виртуальные машины, которые запускает [KubeVirt](https://kubevirt.io). Пропустите его установку, если `kubectl get kubevirt --all-namespaces` показывает KubeVirt в состоянии `Deployed`.

Нодам вашего кластера нужна аппаратная виртуализация, то есть на них должен быть файл `/dev/kvm`. На арендованных виртуальных машинах она называется вложенной виртуализацией и часто выключена. Сеть вашего кластера должна давать каждому поду адрес, до которого доходят пакеты других подов; тест этого чарта выполняется с Calico.

```bash
kubectl apply --server-side -f https://github.com/kubevirt/kubevirt/releases/download/v1.10.0/kubevirt-operator.yaml
kubectl apply -f https://github.com/kubevirt/kubevirt/releases/download/v1.10.0/kubevirt-cr.yaml
kubectl -n kubevirt wait kubevirt/kubevirt --for=condition=Available --timeout=15m
```

Затем закажите машины. Если `storageClass` не задан, при первом добавлении рабочих нод под control plane один раз создаётся заново, потому что устанавливает CoreDNS, и объекты пропадают:

```bash
helm upgrade demo oci://ghcr.io/tym83/yanetes/charts/yanetes --version 0.1.0 \
  --namespace yanetes --reuse-values --set workers.replicas=1
kubectl -n yanetes get virtualmachineinstances
```

Машина скачивает нужные программы уже после запуска и присоединяется к кластеру, когда они установлены. Если под control plane был создан заново, ещё раз перенаправьте порт и посмотрите на ноды:

```bash
kubectl --kubeconfig yanetes.kubeconfig get nodes
```

После того как вы уменьшили число машин, удалите ноды, которых больше нет, начиная с наибольшего номера, например командой `kubectl --kubeconfig yanetes.kubeconfig delete node demo-worker-1`. Рабочая нода ничего не хранит: если перезапустить её снаружи, она загрузится пустой и установит всё заново.

### Установить справочник и упражнения

```bash
helm install handbook oci://ghcr.io/tym83/yanetes/charts/yanetes-handbook --version 0.1.0 \
  --namespace yanetes --create-namespace --wait
helm install lab oci://ghcr.io/tym83/yanetes/charts/yanetes-lab --version 0.1.0 \
  --namespace yanetes --wait
kubectl -n yanetes port-forward service/lab 8080:80
```

Откройте <http://localhost:8080/labs/>. Справочник доступен через `service/handbook` по пути `/handbook/`. С параметром `--set host=lab.example.org` чарт создаёт Ingress с HTTPS, сертификат для него выпускает cert-manager.

### Удалить

```bash
helm uninstall demo handbook lab --namespace yanetes
kubectl delete namespace yanetes
```

Эти команды удаляют и машины, и всё, что хранилось в том кластере.

## На своём компьютере

[kind](https://kind.sigs.k8s.io/) запускает кластер в Docker. На компьютере с процессором amd64, где Docker может занять 4 ГБ памяти, этого хватает для control plane без рабочих нод, справочника и упражнений:

```bash
kind create cluster --name yanetes
```

Дальше выполните команды из разделов [Создать control plane](#создать-control-plane) и [Установить справочник и упражнения](#установить-справочник-и-упражнения). На компьютере с процессором ARM, например на Mac с чипом M, запустятся только справочник и упражнения. Команда `kind delete cluster --name yanetes` удаляет всё.

### Установить ya

`ya` — клиент для [сервисов неймспейсов](docs/SERVICES.ru.md). Сервисы работают на рабочей ноде и устанавливаются с параметром `superapp=true`. Все команды, которых `ya` не знает, она передаёт программе `kubectl`. В `OS` укажите `linux` или `darwin`, в `ARCH` — `amd64` или `arm64`:

```bash
OS=linux ARCH=amd64
cd "$(mktemp -d)"
curl -fsSLO https://github.com/tym83/yanetes/releases/download/v0.1.0/ya-v0.1.0-$OS-$ARCH.tar.gz
curl -fsSLO https://github.com/tym83/yanetes/releases/download/v0.1.0/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS   # on macOS: shasum -a 256 --check --ignore-missing
mkdir -p ~/.local/bin && tar -xzf ya-v0.1.0-$OS-$ARCH.tar.gz -C ~/.local/bin ya
cd - && export PATH="$HOME/.local/bin:$PATH"
```

Проверка должна напечатать `OK`. Сервисы доступны только внутри заказанного кластера, поэтому сначала перенаправьте их порт и не останавливайте эту команду:

```bash
kubectl --kubeconfig yanetes.kubeconfig -n yanetes-system port-forward deployment/superapp 7443:7443
```

В другом терминале подключите неймспейс и посмотрите на его состояние:

```bash
kubectl --kubeconfig yanetes.kubeconfig create namespace shop
ya --kubeconfig yanetes.kubeconfig --superapp https://localhost:7443 -n shop enable --features=search
ya --kubeconfig yanetes.kubeconfig --superapp https://localhost:7443 -n shop status
```

## Если что-то не работает

| Что вы видите | Что делать |
| --- | --- |
| Поды в заказанном кластере остаются в состоянии `Pending`, а `kubectl get nodes` не находит нод | В кластере нет рабочих нод. Укажите в `workers.replicas` 1 или больше |
| Под control plane остаётся в состоянии `Pending` | Причину называет `kubectl describe pod`. Поду нужны нода с процессором amd64 и 880 МиБ памяти; в тенанте проверьте ещё и квоту |
| `superapp runs on a worker: set workers.replicas to 1 or more` | Сервисы включены для кластера без рабочих нод |
| `x509: certificate is valid for ..., not ...` | В kubeconfig записан адрес, которого нет в сертификате. Оставьте `--tls-server-name <service>.<namespace>.svc` или укажите этот адрес в параметре `host` |
| Контейнер `ydb` перезапускается с причиной `OOMKilled` | Увеличьте `memory.ydb` |
| `no matches for kind "VirtualMachine"` | Рабочим нодам нужен KubeVirt, а в этом кластере его нет |
| Машина работает, но нода не появляется | Машина ещё устанавливает программы или не может выйти в интернет. В её консоли видна служба `yanetes-node-setup`: `kubectl -n <namespace> logs -l vm.kubevirt.io/name=demo-worker-0 -c guest-console-log` |
| `ya` или вебхук в заказанном кластере не отвечает вовремя | API-сервер не может обратиться к подам этого кластера. Поду, в котором работает вебхук, нужен `hostNetwork: true` |
| `error: secrets is forbidden` в тенанте | Читайте `tenantsecret`, а не `secret` |

Вопросы и сообщения об ошибках: <https://github.com/tym83/yanetes/issues>.
