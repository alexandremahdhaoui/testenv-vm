# Libvirt provider

The program `testenv-vm-provider-libvirt` creates SSH keys, networks and virtual machines with libvirt. testenv-vm starts the program, so you only name its address below `providers` in `forge.yaml`:

```yaml
providers:
  - name: libvirt
    engine: forge://testenv-vm-provider-libvirt
    default: true
```

The [guide of the libvirt provider](https://github.com/alexandremahdhaoui/testenv-vm/blob/main/docs/libvirt-provider.md) describes the programs that the machine needs, the variables of the provider and all kinds of networks.
