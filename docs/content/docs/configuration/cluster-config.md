+++
title = "Cluster Configuration"
description = "The format of a cluster entry in config.yaml."
icon = "dns"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 330
+++

## Overview

Clusters are defined under `clusters:` in
[`config.yaml`](../config-yaml/#file-location), keyed by name. Add them with
[`gol cluster add`](../../plugins/cluster/#gol-cluster-add) or edit the file with
[`gol config edit`](../../cli-reference/config/). Golem ships with no clusters.

`gol cluster` is provided by the [cluster plugin](../../plugins/cluster/):
`gol plugin install cluster`.

```yaml
active-cluster: staging

clusters:
  staging:
    kube-context: staging-admin@kubernetes
    registries:
      - registry.example.com
    s3:
      bucket: staging-assets
      region: eu-west-1
  local:
    kube-context: kind-local
```

## Fields

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `active-cluster` | string | No | Cluster used when `--cluster` is not given. Set by `gol cluster switch`. |
| `clusters.<name>.kube-context` | string | Yes | kubectl context for the cluster. It must already exist in your kubeconfig. |
| `clusters.<name>.registries` | list | No | Registries that images are pushed to, each a host or `host:port`. Required by commands that push images to the cluster. |
| `clusters.<name>.s3.bucket` | string | No | Bucket for [S3 asset sync](../../cli-reference/deploy/#gol-deploy-s3-assets). When unset it is read from the `s3-config` ConfigMap in the cluster. |
| `clusters.<name>.s3.region` | string | No | AWS region of the bucket |
| `clusters.<name>.s3.access-key` | string | No | Static access key. Set it together with `secret-key`, or leave both unset to use the AWS default credential chain. |
| `clusters.<name>.s3.secret-key` | string | No | Static secret key |

`config.yaml` is written with mode `0600` when it holds secrets.

## Cluster resolution

A command that needs a cluster uses `--cluster`, then `active-cluster`. It fails when neither is
set, when the named cluster is not defined, or when it has no `kube-context`.

[`gol deploy`](../../cli-reference/deploy/#context-guard) also refuses to run when the kubectl
current-context differs from the cluster's `kube-context`.

## Unrecognised keys

Every key not listed above is ignored. Remove stale ones with `gol config edit`, and
use [`gol cluster delete <name>`](../../plugins/cluster/#gol-cluster-delete-name)
to delete entries you no longer use.
