#!/usr/bin/env bash
# Stage the two router filesystems and the missing firewall dependencies before
# Docker starts. Entware uses the 24.10 BusyBox host and its own /opt userspace.
set -euo pipefail
cd "$1"
mkdir -p entware {opkg,apk}/{core,kmods}
openwrt=https://downloads.openwrt.org/releases
wrt24=$openwrt/24.10.6/targets/x86/64
wrt25=$openwrt/25.12.6/targets/x86/64

fetch() {
    curl --proto '=https' -fsSL --retry 3 --max-time 90 -o "$2" "$1"
    printf '%s  %s\n' "$3" "$2" | sha256sum -c -
}

packages() {
    while read -r sha name; do
        fetch "$2/$name" "$1/$name" "$sha"
    done
}

fetch "$wrt24/openwrt-24.10.6-x86-64-rootfs.tar.gz" 24.tar.gz 01b2b505f32316b3061a457cd872dbad5516bed06b4e731bf5b726f9a9e9c43b
fetch "$wrt25/openwrt-25.12.6-x86-64-rootfs.tar.gz" 25.tar.gz 55e52bb34de582a1ebe56bd50f94ff54ac7c77f5bca9cae807656d1930456da4

packages entware https://bin.entware.net/x64-k3.2/archive <<'EOF'
e2b254f51804b4bba7439740f0946f2debdb0f8bbf88de6ab0e48a9e84574e89 opkg_2025.11.05~80503d94-1_x64-3.2.ipk
41ebd2c1cb250f9dbe12a227549fb436d9ae8967ad206e2c1ef5bfeec8e55ddf libgcc_8.4.0-12_x64-3.2.ipk
5344d95490511ff799c18f21760e3985e09925d5c616a44bc8b0534bbd727114 libc_2.27-12_x64-3.2.ipk
a2dab547bd5b42581abce7bb375d013a1c44026ccf9b489757d574f0f74a6735 libssp_8.4.0-12_x64-3.2.ipk
209183b9ab07598743fe9cc6f7159121ca098ac7952032a675dca544046bd14e libpthread_2.27-12_x64-3.2.ipk
ce45ad2aa11207836b67649e74986ea4c8b0e39db1a89b9ebbc25522a9a45d11 librt_2.27-12_x64-3.2.ipk
920af17673a9941e8fa4994def0520cf60595834f62402c5c5865027e90cf283 iptables_1.4.21-5_x64-3.2.ipk
8ab31f4cce02e1ffca4b17ad2d833cada9efde4766f479858efbc38396152c0e zlib_2.3.3-2_x64-3.2.ipk
541abc58189486b13feb792600cab992c2ec5be7d3e7b50d4e42f4bffeba80a5 libopenssl_3.5.9-3_x64-3.2.ipk
644a9323bd90c064db7198b8d6c7cc06fd4631d4b42ca21575ee0f73c05bfe2b libopenssl-conf_3.5.9-3_x64-3.2.ipk
03f663b67cb24d3a4e31af4e5b2daa798e4d619f18e43d09181187a9cec3350f openssl-util_3.5.9-3_x64-3.2.ipk
EOF

packages opkg/core "$wrt24/packages" <<'EOF'
df6b03f81a0ca75d8da09635efd9176657ce21852a9c40a5047286045622a523 Packages.gz
b1ef18d80de2cac1c943ddac731c9905a33fb06c195dcbdcd2e67bc7742c390e Packages.sig
73a5e364743dbe0ae2cd01fd35a6968b52c1256eceb06dadbd5aeeb62426f401 iptables-nft_1.8.10-r1_x86_64.ipk
006e43a65bfbca246428c9710a16f723a6a73fe2ae261316a2ca0ea2150e9f1d xtables-nft_1.8.10-r1_x86_64.ipk
d5c64b874b09cca25222e9adb5a29d5aee5218c08a35fb723178ecba7ded74de libiptext0_1.8.10-r1_x86_64.ipk
f2261e440195485114acda71396b1fb36ae3db3db2a0900c49425211528cb451 libxtables12_1.8.10-r1_x86_64.ipk
73c4b9262ff72cbf5b1817dbe325fca111bf26aedf75a991ceb1f7467d0013e5 libiptext6-0_1.8.10-r1_x86_64.ipk
46b3f9c10f60f94007a07971321b08e6c69477389a8b18846b739e2777a8bfba libiptext-nft0_1.8.10-r1_x86_64.ipk
EOF
packages opkg/kmods "$wrt24/kmods/6.6.127-1-50daf8372d971124fb3519e8d87e02ae" <<'EOF'
085c9029c045a67af8427ec4718b87037e3c556b95d5b2eda4016639617d264e Packages.gz
3dbca393552256c618692b39ccdff8fe28a8f94101ff847bbd4e23046f84c89c Packages.sig
cf0268aa39f16c9cd98360d964ccb24b69e07ed3a4f8e1403ff528fe39327edf kmod-ipt-core_6.6.127-r1_x86_64.ipk
ca451e4090d67a8577264941c89c2139947fd38fbc05691464f1d5d66055ca23 kmod-nf-ipt_6.6.127-r1_x86_64.ipk
7aec098d64bd492811464269826827bc2f973cc6d45ea0f96a23f39f4550e606 kmod-nft-compat_6.6.127-r1_x86_64.ipk
EOF

packages apk/core "$wrt25/packages" <<'EOF'
e02db5e65f73e48359cc4fc75e8995d021ab392548d978d2cea8ed89c33c395c packages.adb
63bb8b89f36d2a6e0613bc590eabdb6fb94569ce205c6f31ddab7cfcf27e7193 iptables-nft-1.8.10-r3.apk
3647a8045919309f6a67b99c2a0d08a166c2c190f6571f5f238a3e447eabd784 xtables-nft-1.8.10-r3.apk
c9b03303005003caa989d0803f0942be933a652134429c1f8e5fcf6e7c710a89 libiptext0-1.8.10-r3.apk
e642f005e8df7ea6b17b9201dc1ed8b9bc39cf7d3b4ad0932c3b2dd24868c942 libxtables12-1.8.10-r3.apk
5568c1e39089caec8da76cb2ff715fef50472130e59224b1cf5d4bc46066fadb libiptext6-0-1.8.10-r3.apk
93737f973e0341f05e31f7b9b004616ea9b9714c85a8c5fff0b9535c6221246d libiptext-nft0-1.8.10-r3.apk
EOF
packages apk/kmods "$wrt25/kmods/6.12.112-1-b4125196ecec75391093e1e2edeba490" <<'EOF'
ce8105f6fe7a6070c5964fd02174d637606ccf96d6d8f42078e6efe726a0c6cb packages.adb
4d0a4ab191f9ec43fdd0ec3d017db63c31acf109a3d7c48441eea0184912d2c2 kmod-ipt-core-6.12.112-r1.apk
563576e830469c65b245c12194386e91b3ddf4fdddb0e6fcf54cb56c366d7a8d kmod-nf-ipt-6.12.112-r1.apk
9423b2c5c6ba79e193cb170248684e5ec78c71e78d4b4435e05f97a74da03493 kmod-nft-compat-6.12.112-r1.apk
EOF
