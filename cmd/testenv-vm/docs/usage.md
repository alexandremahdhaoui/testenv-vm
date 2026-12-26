# testenv-vm

**Provider-based VM test environment subengine for Forge.**

> "I need to spin up VMs with networking and SSH access for integration tests, but managing libvirt, cloud-init, and cleanup is painful. testenv-vm handles all of that through a simple YAML spec."

## What problem does testenv-vm solve?

testenv-vm orchestrates VM test environments through pluggable provider MCP servers. It manages SSH keys, networks, and VMs with automatic dependency resolution and cleanup.

## Table of Contents

- [Quick Start](#quick-start)
- [Configuration Reference](#configuration-reference)
- [Resource Types](#resource-types)
- [Template Syntax](#template-syntax)
- [Image Management](#image-management)
- [When a Deletion Fails](#when-a-deletion-fails)
- [Environment Variables](#environment-variables)

## Quick Start

```yaml
# forge.yaml
testenv:
  engine: forge://github.com/alexandremahdhaoui/testenv-vm/cmd/testenv-vm
  spec:
    providers:
      - name: libvirt
        engine: forge://github.com/alexandremahdhaoui/testenv-vm/cmd/providers/testenv-vm-provider-libvirt
        default: true
    keys:
      - name: vm-ssh
        spec:
          type: ed25519
    networks:
      - name: test-net
        kind: bridge
        spec:
          cidr: 192.168.100.1/24
          dhcp:
            enabled: true
            rangeStart: 192.168.100.10
            rangeEnd: 192.168.100.100
    vms:
      - name: worker
        spec:
          memory: 2048
          vcpus: 2
          network: test-net
          disk:
            baseImage: "{{ .DefaultBaseImage }}"
            size: 20G
          boot:
            order:
              - hd
          cloudInit:
            hostname: worker
            users:
              - name: testuser
                sudo: "ALL=(ALL) NOPASSWD:ALL"
                sshAuthorizedKeys:
                  - "{{ .Keys.vm-ssh.PublicKey }}"
```

### Providers

The `engine` of a provider is an address with `forge://`. `forge config validate` refuses a path, an unknown name and an address that is not on your allow list. A provider of testenv-vm starts in the version of testenv-vm when its address names no version, so only the address of testenv-vm needs a version. testenv-vm refuses the old scheme `go://` and names the new address.

One environment can use several providers. A provider of another repository needs its complete address with a version:

```yaml
providers:
  - name: libvirt
    engine: forge://testenv-vm-provider-libvirt
    default: true
  - name: cloud
    engine: forge://github.com/acme/machines/cmd/testenv-vm-provider-cloud@v1.2.0
vms:
  - name: worker
    provider: cloud
    spec:
      memory: 2048
      vcpus: 2
```

forge starts a program of another repository only when the allow list of your user names its address. The allow list is the file `~/.config/forge/config.yaml`:

```yaml
allow:
  - github.com/acme/machines
```

The signed list of forge names only the engines of the toolchain. Go compiles a provider of another repository from its source, so your machine needs Go for such a provider. [DESIGN.md](https://github.com/alexandremahdhaoui/testenv-vm/blob/main/DESIGN.md) describes the tools that a provider must have.

## Configuration Reference

| Field | Type | Description |
|-------|------|-------------|
| `stateDir` | string | Directory of the records. Choose one that no cleanup empties, so not below `/tmp` |
| `artifactDir` | string | Directory for storing artifacts (keys, logs) |
| `cleanupOnFailure` | bool | Clean up resources on failure (default: true) |
| `imageCacheDir` | string | Directory for caching VM base images |
| `defaultBaseImage` | string | Path of a disk image, which a VM names as `{{ .DefaultBaseImage }}` |
| `providers` | array | Provider configurations (required) |
| `defaultProvider` | string | Name of default provider |
| `keys` | array | SSH key resources |
| `networks` | array | Network resources |
| `vms` | array | VM resources |

## Resource Types

### Keys

SSH key pairs for VM authentication.

```yaml
keys:
  - name: my-key
    spec:
      type: ed25519  # or rsa, ecdsa
      bits: 4096     # for rsa
      comment: "test key"
```

### Networks

Network infrastructure with optional DHCP/DNS.

```yaml
networks:
  - name: my-net
    kind: bridge  # or libvirt, dnsmasq
    spec:
      cidr: 192.168.100.1/24
      gateway: 192.168.100.1
      dhcp:
        enabled: true
        rangeStart: 192.168.100.10
        rangeEnd: 192.168.100.100
```

Every environment moves each network with a `cidr` of /24 or smaller to an address range of its own, so two environments can run at the same time. The cloud-init texts and addresses of the VMs move with the network. A network keeps its declared range when `readiness.tcp.address` of a VM names an address in it, because such a guest holds a fixed address. A network wider than /24 keeps its range too.

### VMs

Virtual machines with cloud-init configuration.

```yaml
vms:
  - name: my-vm
    spec:
      memory: 2048
      vcpus: 2
      network: my-net
      disk:
        baseImage: "{{ .Images.ubuntu.Path }}"
        size: 20G
      boot:
        order:
          - hd
      cloudInit:
        hostname: my-vm
        packages:
          - curl
          - jq
        users:
          - name: testuser
            sshAuthorizedKeys:
              - "{{ .Keys.my-key.PublicKey }}"
```

All resources start at the same time, and each one waits only for the resources that it needs. A VM needs its networks and every key, image, network and VM that its templates name. The position in the list has no meaning. Name other needs with `dependsOn`, for example a VM that boots from the network that another VM serves:

```yaml
vms:
  - name: boot-server
    spec:
      memory: 1024
  - name: boot-client
    dependsOn:
      - boot-server
    spec:
      memory: 1024
```

A needed VM counts as ready when its `readiness` checks pass, or without checks when it has an address. The deletion runs in the other direction. The first failure and Ctrl-C stop the create and delete what exists. A second Ctrl-C ends testenv-vm at once, and the record stays for a later `delete`. The log names the plan, the need that each resource waited for, and the longest path.

testenv-vm tells forge the name of each variable before the create. `<NAME>` is the name of the entry in capital letters, with `_` in place of `-` and `.`. A variable is always there, and its value is empty when the provider found no value, for example no address of a VM without `readiness`.

| Variable | Value |
|---|---|
| `TESTENV_VM_NAME_PREFIX` | the text before the name of each resource of this environment |
| `TESTENV_KEY_<NAME>_PRIVATE_PATH` | path of the private key |
| `TESTENV_NETWORK_<NAME>_IP` | address of the gateway |
| `TESTENV_NETWORK_<NAME>_INTERFACE` | name of the bridge on this machine |
| `TESTENV_VM_<NAME>_IP` | address of the VM |
| `TESTENV_VM_<NAME>_DOMAIN` | name of the VM at the provider |
| `TESTENV_VM_<NAME>_CONSOLE_OUTPUT` | path of the log of the serial console |
| `TESTENV_VM_<NAME>_SSH` | command that opens a shell on the VM |

Every VM logs its serial console to `console/<vm>.log` in the testenv artifact directory, exported as `TESTENV_VM_<NAME>_CONSOLE_OUTPUT`. virtlogd rotates the log at 2 MiB. The older output stays readable in `<vm>.log.0`, and virtlogd creates a new log that the gate user cannot read.

The network interfaces of a VM take the PCI slots from 2 on, so Ubuntu calls the first one `ens2` and the second one `ens3`. The screen of the VM stays fixed at slot 30, which is `0x1e`, because a screen without a fixed slot takes slot 2 and renames every interface.

### Booting an ISO

`cdrom` attaches an ISO as the first cdrom device. The entry `cdrom` in `boot.order` boots it. A VM with a cdrom and no `baseImage` gets an empty qcow2 disk of the declared size. `readiness.tcp` waits for a port on the address the DHCP lease reveals.

```yaml
images:
  - name: talos-metal-amd64
    spec:
      source: https://github.com/siderolabs/talos/releases/download/v1.14.0/metal-amd64.iso
      sha256: 630b8a0fd3461b83189c04c42c208aaeabdb30b2b701868e48704de69d620c86
networks:
  - name: talos-net
    kind: nat
    spec:
      cidr: "192.168.232.0/24"
vms:
  - name: talos
    spec:
      memory: 2048
      vcpus: 2
      network: talos-net
      disk:
        size: 10G
      cdrom: "{{ .Images.talos-metal-amd64.Path }}"
      boot:
        order:
          - cdrom
      readiness:
        tcp:
          port: 50000
          timeout: 5m
```

### Booting a raw image on a declared gateway

A `.gz` source is verified over the compressed bytes and decompressed beside it. The base image format is detected, so a raw image works as a backing file. `gateway` places the host at that address instead of the first one in the CIDR. `readiness.tcp.address` names a static guest address no lease reveals, and the provider reports it as the VM address.

```yaml
images:
  - name: openwrt-x86-64
    spec:
      source: https://downloads.openwrt.org/releases/24.10.8/targets/x86/64/openwrt-24.10.8-x86-64-generic-ext4-combined.img.gz
      sha256: 23872c64fdb66d0765e0d17f71453a66e7a91e9ecb10606d5f738e6d166e14ae
networks:
  - name: openwrt-lan
    kind: nat
    spec:
      cidr: "192.168.1.0/24"
      gateway: "192.168.1.254"
      dhcp:
        enabled: false
vms:
  - name: openwrt
    spec:
      memory: 512
      vcpus: 1
      network: openwrt-lan
      disk:
        baseImage: "{{ .Images.openwrt-x86-64.Path }}"
        size: 1G
      boot:
        order:
          - hd
      readiness:
        tcp:
          address: "192.168.1.1"
          port: 22
          timeout: 5m
```

## Template Syntax

Resources can reference each other using Go templates:

| Template | Description |
|----------|-------------|
| `{{ .Keys.<name>.PublicKey }}` | SSH public key content |
| `{{ .Keys.<name>.PrivateKeyPath }}` | Path to private key file |
| `{{ .Networks.<name>.CIDR }}` | Network CIDR |
| `{{ .Networks.<name>.IP }}` | Network gateway IP |
| `{{ .Images.<name>.Path }}` | Path to cached image |
| `{{ .DefaultBaseImage }}` | Default base image path |

A resource waits for every resource that its templates name. A template that reads a whole kind, for example `{{ range .Keys }}`, waits for all resources of this kind. A template that hands over all values at once, for example `{{ . }}`, is refused, because its needs stay unknown. A template that prints an empty value is an error. Ask with `{{ if }}` when a value may be empty. Ask with `{{ if index .Env "X" }}` when the variable `X` may be unset.

## Image Management

Define images to download and cache:

```yaml
images:
  - name: ubuntu
    spec:
      source: ubuntu:24.04  # well-known reference
  - name: custom
    spec:
      source: https://example.com/image.qcow2
      sha256: abc123...
```

Well-known images: `ubuntu:24.04`, `ubuntu:22.04`, `debian:12`

`customize` installs packages and runs commands in the image before the first VM starts:

```yaml
images:
  - name: ubuntu
    spec:
      source: ubuntu:24.04
      customize:
        packages:
          - curl
        runcmd:
          - systemctl enable ssh
```

The program `virt-customize` does this work as your normal user, and it needs a Linux kernel that your user can read. testenv-vm checks the kernel before it downloads the image, and it refuses by name when it finds no kernel or a kernel that only root reads.

Ubuntu lets only root read the kernel. Run this command once, and again after an update installs a new kernel:

```shell
sudo chmod 0644 /boot/vmlinu?-*
```

WSL has no kernel in `/boot`. Run this command once on WSL:

```shell
sudo apt-get install --yes --no-install-recommends linux-image-virtual && sudo chmod 0644 /boot/vmlinu?-*
```

A kernel in another directory works without root. Name it with the variables `SUPERMIN_KERNEL`, `SUPERMIN_KERNEL_VERSION` and `SUPERMIN_MODULES`. The directory of `SUPERMIN_MODULES` needs the file `modules.dep` from `depmod`.

## When a Deletion Fails

testenv-vm starts only providers with a `forge://` address. Delete two kinds of old environments with the old testenv-vm before you update:

- An environment whose record names the provider with `go://`. The releases up to v0.16.0 wrote such records.
- An environment whose record names the provider by a path, for example `./build/bin/testenv-vm-provider-libvirt`. The releases up to v0.62.0 wrote such records.

The new testenv-vm refuses to delete such an environment, so its virtual machines stay. After an update, follow two steps to delete it:

1. Open the record that the error names. Replace the value of `engine` in `spec.providers` with the `forge://` address of the provider, for example `forge://testenv-vm-provider-libvirt`.
2. Run `forge test delete-env <stage> <testID>` again.

A failed `delete` returns an error and keeps the record of the environment. The record is the file `{stateDir}/state/testenv-<testID>.json`, and the error names its full path. Run `forge test delete-env <stage> <testID>` again when the provider works.

Some providers can never delete a resource, for example because the machine that held it is gone. In this case follow three steps:

1. Delete the resources that the error names by hand.
2. Remove the record file that the error names.
3. Delete the environment again. testenv-vm then has nothing to do and reports success. An environment of an older testenv-vm also needs its entry removed from the artifact store of forge.

`delete` works only on the entry of testenv-vm that forge calls it for. One environment can hold two entries of testenv-vm, and the record names its entry with a digest of the `spec` and the variables that `create` received. A forge before v0.57.0 hands neither of them to `delete`, so `delete` then trusts the metadata `testenv-vm.stateDir`.

`delete` refuses an environment in three cases:

- The record in the state directory belongs to another entry. Nothing gets deleted. Delete the environment again after the other entry is gone.
- No record of the entry exists. The error lists the resources that may still exist with the names that the provider knows. Set `TESTENV_VM_STATE_DIR` to the `stateDir` of forge.yaml, and check it for a typo.
- The directory `{stateDir}/state` is lost, for example after a cleanup of `/tmp`. Delete the resources by hand, and remove the entry of the environment from the artifact store of forge.

## Environment Variables

| Variable | Description | Default |
|----------|-------------|---------|
| `TESTENV_VM_STATE_DIR` | State directory. It wins over `stateDir`. `create` returns the directory as metadata `testenv-vm.stateDir`, and `delete` reads it there. Set the variable to delete an environment that an older testenv-vm created | `.forge/testenv-vm/state` |
| `TESTENV_VM_CLEANUP_ON_FAILURE` | Rollback on failure | `true` |
| `TESTENV_VM_IMAGE_CACHE_DIR` | Image cache directory | `/tmp/testenv-vm/images` |
| `TESTENV_VM_DEBUG` | Enable verbose logging | (unset) |
