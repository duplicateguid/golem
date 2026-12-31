+++
title = "Java"
description = "Maven projects: getting the jar into the output, versions, the Maven cache and Spotless."
icon = "local_cafe"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 120
+++

Build a Java project with Maven, in a container.

## What your project needs

| File or setting | Needed when | Without it |
|-----------------|-------------|------------|
| `pom.xml` in the project directory | Always | The build stops with `pom.xml not found` |
| **A step in the POM that copies the jar to `artifacts/`** | You want any output | **The build passes, the jar stays in `target/`, and `artifacts/projects/<name>/` gets nothing** |
| `maven.compiler.release` | Recommended always | The Maven compiler plugin uses its own default, Java 8 today. The build image has JDK 27, which is not a long-term support release |
| `M2_HOME`, a variable on the host | You want to keep downloads between builds, or format with Spotless | Every build downloads all plugins and dependencies again. See [The Maven cache](#the-maven-cache) |

Only the project directory is mounted in the container, so a parent POM must be inside it or in a Maven repository. Your own `~/.m2/settings.xml` is not used: dependencies come from Maven Central and from the repositories your POM declares.

## A minimal project

```
projects/greeter/
├── pom.xml
└── src/
    ├── main/java/com/example/Greeter.java
    └── test/java/com/example/GreeterTest.java
```

`pom.xml`. The `maven-antrun-plugin` part is the copy step:

```xml
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>com.example</groupId>
  <artifactId>greeter</artifactId>
  <version>0.0.0-SNAPSHOT</version>

  <properties>
    <maven.compiler.release>21</maven.compiler.release>
    <project.build.sourceEncoding>UTF-8</project.build.sourceEncoding>
  </properties>

  <dependencies>
    <dependency>
      <groupId>org.junit.jupiter</groupId>
      <artifactId>junit-jupiter</artifactId>
      <version>6.1.3</version>
      <scope>test</scope>
    </dependency>
  </dependencies>

  <build>
    <plugins>
      <plugin>
        <artifactId>maven-surefire-plugin</artifactId>
        <version>3.7.0</version>
      </plugin>
      <!-- Golem collects artifacts/, not target/. -->
      <plugin>
        <artifactId>maven-antrun-plugin</artifactId>
        <version>3.1.0</version>
        <executions>
          <execution>
            <id>copy-jar-to-artifacts</id>
            <phase>package</phase>
            <goals>
              <goal>run</goal>
            </goals>
            <configuration>
              <target>
                <copy file="${project.build.directory}/${project.build.finalName}.jar" todir="${project.basedir}/artifacts"/>
              </target>
            </configuration>
          </execution>
        </executions>
      </plugin>
    </plugins>
  </build>
</project>
```

`src/main/java/com/example/Greeter.java`:

```java
package com.example;

public final class Greeter {
    private Greeter() {}

    public static String greeting() {
        return "hello";
    }

    public static void main(String[] args) {
        System.out.println(greeting());
    }
}
```

`src/test/java/com/example/GreeterTest.java`:

```java
package com.example;

import static org.junit.jupiter.api.Assertions.assertEquals;

import org.junit.jupiter.api.Test;

class GreeterTest {
    @Test
    void greets() {
        assertEquals("hello", Greeter.greeting());
    }
}
```

In a repository at version 1.2.3, `gol build java greeter` then writes `artifacts/projects/greeter/greeter-1.2.3.jar`.

## What the build does

1. Outside CI, and only when `M2_HOME` is set, runs [`mvn spotless:apply` on the host](#spotless).
2. Sets the repository's version in the POM, with `versions:set`.
3. Runs `mvn package`, which compiles, runs the unit tests and builds the jar. Anything bound to a later phase, such as Failsafe integration tests in `verify`, does not run. `gol build java myapp -- verify` adds that phase.
4. Puts the original `pom.xml` back.

Project type is automatically detected based on the `<packaging>` element in `pom.xml`: `jar`, `pom` or no element is a library, anything else, such as `war`, an executable. Use `--type` to override inference. For both executable and library types, the Maven goal is `package`: the type changes only what Golem prints.

## What the build changes in your project

- **`pom.xml`** is rewritten with the version, then restored from `pom.xml.bak`. A file of your own named `pom.xml.bak` is overwritten and then removed.
- **In a multi-module project, the POMs of the modules are changed and not restored.** Each module keeps the new parent version, and gets a `pom.xml.versionsBackup` beside it. The root is back at its old version, so **the next build fails**, because the modules' parent no longer matches. Restore the module POMs first, for example with `git restore`.
- **`target/`** is deleted and written again. It also gets `<name>-<version>.pom`, a copy of the versioned POM.
- **`artifacts/`** gets what your POM copies there. Golem does not empty it, so jars of earlier versions stay and are copied to the output again. Delete the folder when you want only the newest.
- **Your sources** are reformatted when [Spotless](#spotless) runs.

Add to `.gitignore`:

```
artifacts/
target/
*.versionsBackup
```

## Output

Golem copies everything in the project's `artifacts/` to `artifacts/projects/<name>/`, or the directory given with `--artifact-dir`. It takes nothing from `target/`, test reports included. Copy those in the POM too if you want them.

## The Maven cache

Set `M2_HOME` to the folder that holds your local Maven repository, usually `~/.m2`, and not to a Maven installation. Golem mounts it in the container, where Maven uses the `repository` folder inside it:

```bash
export M2_HOME="$HOME/.m2"
gol build java myapp
```

The folder must exist, or the container does not start. Setting the variable also turns on Spotless in local builds.

## Spotless

Spotless code formatting runs locally when `M2_HOME` is set. Golem then runs `mvn spotless:apply` on the host before the build, so:

- the host needs `mvn` on its `PATH`;
- the POM needs the Spotless plugin (`com.diffplug.spotless:spotless-maven-plugin`). Without it, the build fails with `No plugin found for prefix 'spotless'`.

It does not run when `M2_HOME` is unset, nor in CI. Golem takes any of `CI`, `GITHUB_ACTIONS`, `GITLAB_CI`, `JENKINS_URL`, `GOLEM_CI` and `VERSION_TAG` as a sign of CI. To use the cache for a project without Spotless, set one of them: `CI=true gol build java myapp`.

## Passing `--env`

`--env KEY=VALUE` (repeatable) forwards an extra `-e KEY=VALUE` to the build container, applied after Golem's own `-e` flags so a caller-supplied value wins. Repeat the flag for each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits `KEY` from the host environment.

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the Java project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for build output (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for Maven builds |
| `--pull-policy` / `--pull` | string | `always` | Docker pull policy for the build image (`always`, `missing`, `never`) |
| `--build-args` | string | | Additional Maven arguments, split at spaces. Use a trailing `--` for an argument that contains one |
| `--container-mount-dir` | string | *(built-in default)* | Mount directory inside the container. The default image builds in `/home/build`, so another value also needs `-- --workdir <dir>` |
| `--type` | string | *(auto-detected)* | Project type: `executable` or `library` |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) passes `-DskipTests` to Maven.

## Examples

```bash
gol build java myapp
gol build java myapp --type library
gol build java --project-dir ./projects/myapp --project-name myapp
gol build java myapp --env MAVEN_OPTS=-Xmx2g

gol build java myapp --env MAVEN_OPTS=-Xmx2g -- -DskipITs
```

### Build a Java Project

```bash
gol build java myapp
```

### Build a Java Library Without Tests

```bash
gol build java mylib --type library --skip-validation
```
