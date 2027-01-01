plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.android)
    alias(libs.plugins.kotlin.compose)
}

abstract class AppNoticesTask : DefaultTask() {
    @get:OutputDirectory
    abstract val assetsDirectory: DirectoryProperty
}
// Mirror of the repository LICENSE so that standalone Android source bundles
// use the same grant as the integrated tree.
val gplText = rootProject.file("LICENSE")
val apacheText = rootProject.file("gradle/Apache-2.0.txt")
val releaseLock = project.file("gradle.lockfile")
val prepareAppNotices = tasks.register<AppNoticesTask>("prepareAppNotices") {
    inputs.files(gplText, apacheText, releaseLock)
    doLast {
        val folder = assetsDirectory.get().asFile.resolve("notices")
        folder.mkdirs()
        gplText.copyTo(folder.resolve("gpl.txt"), overwrite = true)
        apacheText.copyTo(folder.resolve("apache.txt"), overwrite = true)
        val coordinates = releaseLock.readLines().filter {
            "releaseRuntimeClasspath" in it.substringAfter("=", "").split(',')
        }.map { it.substringBefore("=") }.filter { it.count { c -> c == ':' } == 2 }
        check(coordinates.isNotEmpty())
        folder.resolve("components.txt").writeText(
            "AndroidX、Kotlin、OkHttp、Okio、ZXing 及运行时依赖 · Apache-2.0\n\n" +
                coordinates.sorted().joinToString("\n"))
    }
}

// Shared production Go sources are compiled for every shipped Android ABI.
// No generated library, local credential or prebuilt module is a source input.
abstract class SetupLibraryTask : Exec() {
    @get:OutputDirectory
    abstract val libraries: DirectoryProperty
    @get:OutputDirectory
    abstract val notices: DirectoryProperty
}
val buildSetupLibrary = tasks.register<SetupLibraryTask>("buildSetupLibrary") {
    if (gradle.startParameter.isOffline) {
        environment("GOPROXY", "off")
        environment("GOTOOLCHAIN", "local")
    }
    val script = rootProject.file("native/build.py")
    val engine = rootProject.file("../internal/remote/localsetup")
    inputs.files(script, rootProject.file("native/main.go"), rootProject.file("native/bridge.c"),
        rootProject.file("../go.mod"), rootProject.file("../go.sum"),
        fileTree(engine) { include("**/*.go"); exclude("**/*_test.go") })
    inputs.property("ndkLocation", providers.environmentVariable("ANDROID_NDK_HOME").orElse(""))
    doFirst {
        commandLine(if (System.getProperty("os.name").startsWith("Windows")) "python.exe" else "python3",
            "-B", script.absolutePath, libraries.get().asFile.absolutePath, notices.get().asFile.absolutePath)
    }
}

android {
    namespace = "org.wayfinder.remote.p0"
    compileSdk {
        version = release(36) { minorApiLevel = 1 }
    }
    buildToolsVersion = "36.1.0"
    defaultConfig {
        applicationId = "org.wayfinder.remote"
        manifestPlaceholders["wayfinderLabel"] = "寻路"
        minSdk = 29
        targetSdk = 36
        versionCode = 10004
        versionName = "1.0.0-rc05"
    }
    buildTypes.getByName("release") {
        isDebuggable = false
        signingConfig = null
    }
    buildFeatures {
        compose = true
        buildConfig = true
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

androidComponents {
    beforeVariants(selector().all()) { variant ->
        if (variant.buildType != "release") variant.enable = false
    }
    onVariants(selector().all()) { variant ->
        requireNotNull(variant.sources.assets).addGeneratedSourceDirectory(
            prepareAppNotices, AppNoticesTask::assetsDirectory,
        )
        requireNotNull(variant.sources.jniLibs).addGeneratedSourceDirectory(
            buildSetupLibrary, SetupLibraryTask::libraries,
        )
        requireNotNull(variant.sources.assets).addGeneratedSourceDirectory(
            buildSetupLibrary, SetupLibraryTask::notices,
        )
    }
}

kotlin { jvmToolchain(17) }

dependencyLocking { lockAllConfigurations() }

dependencies {
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.material)
    implementation(libs.compose.activity)
    implementation(libs.okhttp)
    implementation(libs.zxing.core)
}
