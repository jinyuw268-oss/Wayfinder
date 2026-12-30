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
        versionCode = 10000
        versionName = "1.0.0-rc01"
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
