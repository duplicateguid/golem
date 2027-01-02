+++
title = "Deploying to a cluster"
description = "Install your image and its Helm chart, first on a cluster on your own machine, then on a real one."
icon = "rocket_launch"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 170
+++

**What you end up with:** your image running from your Helm chart, on a [kind](https://kind.sigs.k8s.io)
cluster on your own machine. The last step moves the same setup to a cluster with a registry.

The example is a project `hello`, a web server on port 8080. Its image is `images/hello` and its chart is
`helm-charts/hello`.

## What you need first

- A repository whose image builds with [`gol build images`](../../cli-reference/build/#gol-build-images-name),
  and a `version.yaml`. To get what a project builds into that image, see
  [Put a project into an image](../project-into-image/).
- `helm`, `kubectl` and `kind` on your `PATH`, and `jq` for one command below.
- The `cluster` plugin: `gol plugin install cluster`.

## 1. Write the chart

Golem checks a chart before it packages it, and a chart from `helm create` does not pass. This one does.

`helm-charts/hello/Chart.yaml`:

```yaml
apiVersion: v2
name: hello
version: 0.0.0   # golem packages the chart with the repository's version
description: The hello service
maintainers:
  - name: Hello team
    email: hello@example.com
dependencies:
  - name: golem-common
    version: 0.1.0
    repository: oci://ghcr.io/duplicateguid/golem/charts
```

`helm-charts/hello/values.yaml`:

```yaml
images:
  main:
    image: hello
```

`helm-charts/hello/templates/deployment.yaml`:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: hello
  labels:
    chart/name: {{ .Chart.Name }}
    chart/version: {{ .Chart.Version }}
spec:
  replicas: 1
  revisionHistoryLimit: 1
  selector:
    matchLabels:
      chart/name: {{ .Chart.Name }}
  template:
    metadata:
      labels:
        chart/name: {{ .Chart.Name }}
        chart/version: {{ .Chart.Version }}
    spec:
      containers:
        - name: hello
          image: {{ include "golem.image.v1" (list $ $.Values.images.main) }}
          imagePullPolicy: {{ template "golem.imagepullpolicy.v1" $ }}
          ports:
            - containerPort: 8080
```

`helm-charts/hello/templates/service.yaml`:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: hello
  labels:
    chart/name: {{ .Chart.Name }}
    chart/version: {{ .Chart.Version }}
spec:
  selector:
    chart/name: {{ .Chart.Name }}
  ports:
    - port: 80
      targetPort: 8080
```

`golem.image.v1` comes from the
[`golem-common`](https://github.com/duplicateguid/golem/blob/main/helm-charts/golem-common/README.md) chart.
It writes the image as `<global.registry>/hello:<chart version>`. Golem gives the chart and the image the same
version, so the chart always asks for the image that was built with it.

## 2. Let the taskfile install it

```bash
gol generate taskfile
```

This adds an `install-charts` task with one line for each chart, which `gol deploy` runs. A library chart
(`type: library` in its `Chart.yaml`) cannot be installed, so it gets none. In a repository that
already has the task, add the line for the new chart, as in
[the task's default](../../cli-reference/deploy/#plan-preview).

Helm downloads the dependency to `helm-charts/hello/charts/`. Keep it out of git, then commit everything,
because the version comes from the commit:

```bash
echo 'helm-charts/*/charts/' >> .gitignore
git add -A && git commit -m "feat: add a chart"
```

## 3. Create the cluster and tell Golem about it

```bash
kind create cluster --name golem-guide
gol cluster add --non-interactive --name local --kube-context kind-golem-guide --set-active
```

```text
Cluster summary
  Cluster Name:  local
  Kube Context:  kind-golem-guide
  Registries:    (none)
Cluster added to /home/you/.config/golem/config.yaml
Active cluster set to "local"
Switched kubectl context to "kind-golem-guide"
```

A cluster in Golem is a name for a kubectl context. The entry is in your own `config.yaml`, not in the
repository, so each person who deploys adds it.

## 4. Point the chart at local images

Settings for one cluster go in an override file. Create
`chart-overrides/local/default/hello-overrides.yaml`:

```yaml
global:
  registry: localhost
```

`local` is the cluster's name in Golem, and `hello` is the chart's. Commit the file.

## 5. Build, and load the image

```bash
gol build
VERSION=$(gol repo-version --json | jq -r .version_tag)
docker tag hello:$VERSION localhost/hello:$VERSION
kind load docker-image localhost/hello:$VERSION --name golem-guide
```

The build writes `helm-charts/hello/Chart.lock`, which step 2's commit does not include. Commit it too.

A kind cluster cannot see the images on your machine, so `kind load` copies this one in. There is no registry
yet. `localhost/` is only a name here: it keeps the cluster from looking for `hello` on Docker Hub.

## 6. Preview, then deploy

```bash
gol deploy charts --plan
```

```text
Plan for: gol deploy (install-charts, test-charts)
  1. Install charts  task       → task install-charts CLUSTER=local CLUSTER_ARG='--cluster local' KUBE_CONTEXT_ARG='--kube-context kind-golem-guide'  (from taskfile.yml)  (profile: default — applied)
  2. Test charts     skipped    (--run-helm-tests not set)                                                                                                                 (profile: not applicable)

Override profile: default (cluster: local)
  applied in order: chart-overrides/local/default/

  hello
    override files (helm -f order):
      1. chart-overrides/local/default/hello-overrides.yaml [default]
    merged values:
      global:
        registry: localhost
```

```bash
gol deploy charts
```

```text
Installing Helm charts to cluster "local"
Using override file: chart-overrides/local/default/hello-overrides.yaml [default]
Target: cluster local (kube-context kind-golem-guide, namespace from kube-context)
Installing Helm chart hello
Release "hello" does not exist. Installing it now.
NAME: hello
NAMESPACE: default
STATUS: deployed
REVISION: 1
Helm chart installation complete
```

(Some lines are left out.) Use `gol deploy charts` here and not `gol deploy`, which also pushes the images and
stops when the cluster has no registry.

## Check it

```bash
kubectl get pods
kubectl port-forward service/hello 8088:80
```

```text
NAME                    READY   STATUS    RESTARTS   AGE
hello-f7bd4585c-v4rxg   1/1     Running   0          5s
```

While the second command runs, open `http://localhost:8088` or, in another terminal:

```bash
curl localhost:8088
```

```text
hello 0.1.0-dev.3.h07242e7
```

To deploy a change, commit it and repeat steps 5 and 6. Without a commit the version stays the same, and Golem
installs the chart package it built before.

To clean up, run `gol cluster delete local` and `kind delete cluster --name golem-guide`.

## 7. Move to a real cluster

Add the cluster with the registry it pulls from, and an override file with the same registry:

```bash
gol cluster add --non-interactive --name staging --kube-context <context> \
  --registries registry.example.com --set-active
```

```yaml
# chart-overrides/staging/default/hello-overrides.yaml
global:
  registry: registry.example.com
```

Log in to the registry with `docker login`, then build, push and install in one command:

```bash
gol deploy --plan
gol deploy
```

The cluster must be able to pull from the registry too. A private one needs an
[image pull secret](https://kubernetes.io/docs/tasks/configure-pod-container/pull-image-private-registry/).

{{< callout type="info" >}}
Steps 1 to 6 were run for this guide on kind 0.32.0 with Podman. Step 7 was run during the review: `gol deploy` built, pushed to a registry and installed the chart on kind 0.32.0, with a registry on the same machine and no login. A remote registry and `docker login` were not tried.
{{< /callout >}}

## What goes wrong

| What you see | Why, and what to do |
|--------------|---------------------|
| `Deployments must have revisionHistoryLimit set to 0 or 1`, or another `Blocking` finding | The chart breaks one of [Golem's chart rules](https://github.com/duplicateguid/golem/blob/main/images/golem-helm-build/README.md#problems-detected-and-reported). Only findings of severity ERROR stop the build |
| `cluster "local" has no registries configured` | You ran `gol deploy`. Without a registry, use `gol deploy charts` |
| The deploy hangs for five minutes, then `context deadline exceeded` | A pod did not start. `kubectl get pods` shows why. `ImagePullBackOff` means that the cluster cannot get the image: load the image of this version, or compare the registry in the override file, then deploy again |
| `refusing to deploy: kubectl current-context is "other"` | kubectl points at another cluster than Golem. Run `gol cluster switch local` |
| `namespaces "..." not found` | Add `--create-namespace` to `--namespace` |
| An error that names your override file | Its name must be `<chart>-overrides.yaml`. See [Override-profile errors](../../cli-reference/deploy/#override-profile-errors) |
| `requires setting systemd property "Delegate=yes"` from kind | You use rootless Podman or Docker. See [kind's page on it](https://kind.sigs.k8s.io/docs/user/rootless/) |

## Reference

- [`gol deploy`](../../cli-reference/deploy/): every flag, the context guard and override files
- [Cluster plugin](../../plugins/cluster/) and [Cluster Configuration](../../configuration/cluster-config/)
- [Helm test profiles](../helm-test-profiles/): more than one configuration for a cluster
