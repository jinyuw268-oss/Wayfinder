package cfsetup

// Runtime downloads only. Alpine Linux v3.23 main (x86_64, aarch64) and
// Cloudflare's cf 1.4.0 npm release. Each entire archive is pinned. Only the
// listed regular members are used, never an installer, package hook or link.
// Keep shared libraries private to this one child. Neither OpenWrt's package
// database nor the router's library search path is changed.
const (
	alpineBase = "https://dl-cdn.alpinelinux.org/alpine/v3.23/main/"
	cliURL     = "https://registry.npmjs.org/cf/-/cf-1.4.0.tgz"
)

type pin struct {
	size   int64
	sha256 string
}
type packageFile struct {
	name         string
	amd64, arm64 pin
	files        map[string]string
}

var cliPin = pin{3024640, "a7a2f64e0043575a95d843e843a4d09d23a216852ddc2ff5123383733ea90ec5"}
var packages = []packageFile{
	{"nodejs-24.24.0-r0.apk",
		pin{18601289, "5c7746b02974ff91309ca112a5cb46921900440d90967b6d8dc88da98524cf60"},
		pin{17996548, "0ece66751795f6be4646dab49eafe8ed8ef95cb9b579bd794f348d775d8db6ea"},
		map[string]string{
			"usr/bin/node": "node",
		}},
	{"libcrypto3-3.5.10-r0.apk",
		pin{1981270, "e36330f81a5177dcb9d77d14ea8a19563269a45d5bf7e8f8b6f4d54d4a51f86f"},
		pin{2288416, "233e91c5384879545d29a74188591e6e8022936715703ca5bbb39035ef821650"},
		map[string]string{
			"usr/lib/libcrypto.so.3": "libcrypto.so.3",
		}},
	{"icu-libs-76.1-r1.apk",
		pin{1920286, "c6b53c168bb1af380fcbc305ff9e25c30e3cab756165fd7b8f77d4dac132aa4d"},
		pin{1924646, "652915ddcaa46370bc5e0cade07b80497feddd85a4ac5631d9d0f82e1227e897"},
		map[string]string{
			"usr/lib/libicudata.so.76.1": "libicudata.so.76",
			"usr/lib/libicui18n.so.76.1": "libicui18n.so.76",
			"usr/lib/libicuuc.so.76.1":   "libicuuc.so.76",
		}},
	{"icu-data-en-76.1-r1.apk",
		pin{1016029, "82d55e064ca2ff15e6ef6c3b7009eb2e869469f56f36c0d84411b265825a3251"},
		pin{1016013, "1a072bb4a9a036a7fc239a94f9e691df059cecfbd92f2058bf4f261cc6636e00"},
		map[string]string{
			"usr/share/icu/76.1/icudt76l.dat": "icudt76l.dat",
		}},
	{"libstdc++-15.2.0-r2.apk",
		pin{961296, "d4be2967a06d78b499f5e136323f4ebe51ad367b381933b3369539499c4f5752"},
		pin{908978, "10d72e25f6fcc0f3d9fdd801c9bdaed81d6e836aa2b65b63f25d2d97f860a7d1"},
		map[string]string{
			"usr/lib/libstdc++.so.6.0.34": "libstdc++.so.6",
		}},
	{"sqlite-libs-3.54.1-r2.apk",
		pin{892008, "f13eb186d7b29cbc1f86278657137120acaab7c72bf872b6b0e40db9517a16e1"},
		pin{866946, "5e903b7f36be2bf2b367c8378e81a0e8607c1fb665e20790ad7b5cf316b3394b"},
		map[string]string{
			"usr/lib/libsqlite3.so.3.54.1": "libsqlite3.so.0",
		}},
	{"brotli-libs-1.2.1-r0.apk",
		pin{429434, "cf3dc08928958bb42fe71c07a179ca33adb9e2c341daa29d88777061956d84f5"},
		pin{424994, "bec9ee522095e9fd01113d8732119847944e3152f228034246a33e2ab82e4195"},
		map[string]string{
			"usr/lib/libbrotlicommon.so.1.2.1": "libbrotlicommon.so.1",
			"usr/lib/libbrotlidec.so.1.2.1":    "libbrotlidec.so.1",
			"usr/lib/libbrotlienc.so.1.2.1":    "libbrotlienc.so.1",
		}},
	{"libssl3-3.5.10-r0.apk",
		pin{383417, "789b9a61675f4c0318818a892b3d5764837d3e9d72683cd86b92d392385c4fa3"},
		pin{374381, "ff7acc47c314b825b88f64b9dcbb79fa59d679bca04a27bb311412adb9b0863b"},
		map[string]string{
			"usr/lib/libssl.so.3": "libssl.so.3",
		}},
	{"zstd-libs-1.6.0-r1.apk",
		pin{346649, "6b4ba996d4d41a361bd7d1fd2cd0fedd2436d3cec5fc944d7b489ad7f5621960"},
		pin{333445, "621c9247644e398fd3d32bba10fbf68c18f05b7941f1d055c4d48311fbfa9673"},
		map[string]string{
			"usr/lib/libzstd.so.1.6.0": "libzstd.so.1",
		}},
	{"simdutf-7.5.0-r1.apk",
		pin{236804, "6ca498fdaf3eae672e656f3746c2b4a4740a1924d1210af43ec6233b4a5a1476"},
		pin{92168, "8378961d2da9cc5043ea9545d9e20fbef931a445ef1564ac78f0f79feebab91b"},
		map[string]string{
			"usr/lib/libsimdutf.so.27.0.0": "libsimdutf.so.27",
		}},
	{"ada-libs-3.3.0-r0.apk",
		pin{234020, "5afb61331b184c47e91d0637ecb706aaf30e9270e845a6c0417235bdec2009c1"},
		pin{232253, "a15395e2a63e0845bd7c45055ec34c71a9b2f5c551d4af71c213262bb64334c7"},
		map[string]string{
			"usr/lib/libada.so.3.3.0": "libada.so.3",
		}},
	{"c-ares-1.34.9-r0.apk",
		pin{113079, "90a5da68630b32cddbd5e5fd68f0f244f065f812f97fded3252800dbe6c6c85c"},
		pin{110972, "2af302c4a232fff2abeb56ec9f16edabdb06f0e5f8d040d6e466e91f1c473d00"},
		map[string]string{
			"usr/lib/libcares.so.2.19.8": "libcares.so.2",
		}},
	{"simdjson-3.12.0-r0.apk",
		pin{99532, "1dfe639550b5457018b7993a9ac9417a6b3d0e4ecbbdacf0ef0e3b42582173e4"},
		pin{52042, "104c57c009c5ea1bb5bad752d7bac4fe66a874cb4ebacf69f0c96c37dfae833f"},
		map[string]string{
			"usr/lib/libsimdjson.so.25.0.0": "libsimdjson.so.25",
		}},
	{"libgcc-15.2.0-r2.apk",
		pin{80358, "4279d14cbf43311312d3a7d43619f4c15ede2e46d5608ba421ed157ded57c700"},
		pin{66324, "eaaafda78fde1c904e1741680ddea91649f051e29a343152c8a4327605704b0f"},
		map[string]string{
			"usr/lib/libgcc_s.so.1": "libgcc_s.so.1",
		}},
	{"nghttp2-libs-1.69.0-r0.apk",
		pin{63226, "e52a5325b8720449ed4f123a33202794361b6b164c127abdb4b3c057467e7a41"},
		pin{63628, "2e17aa1d7d4a37b2d029210d239b8b2e4ac40748d9a8c8912a6b607011034fd1"},
		map[string]string{
			"usr/lib/libnghttp2.so.14.29.4": "libnghttp2.so.14",
		}},
	{"zlib-1.4-r0.apk",
		pin{56762, "22ff5ae6b704ac1786d6565dcb3f5dde489e44a5038297a565382b76f656ee08"},
		pin{55052, "c9bc3c75104ffba5785277b38eb83bf90ea83539e3bb26c617864fb78dcb4462"},
		map[string]string{
			"usr/lib/libz.so.1.4": "libz.so.1",
		}},
}
