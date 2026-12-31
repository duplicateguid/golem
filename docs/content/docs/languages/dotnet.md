+++
title = ".NET"
description = "Solutions, the build configuration file, test categories, and what is published or packed."
icon = "apps"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 130
+++

Build a .NET project in a container with the .NET SDK. The project's `build-config.yaml` says what to publish and pack.

## What your project needs

| File or setting | Needed when | Without it |
|-----------------|-------------|------------|
| One `.sln` file in the project directory itself | Always | The build stops with `no .sln file found`. A `.csproj` alone is enough to be detected as .NET, but not to build. Two `.sln` files are an error too |
| `build-config.yaml` with a `publish` or `pack` entry | Always | The command fails. When the file is missing, it suggests an example based on your project structure |
| **The category `UnitTest` on each test** | You want the tests to run | **Tests without it are left out, and the build passes.** See [Test categories](#test-categories) |
| The `coverlet.collector` package in each test project | You want coverage | Tests run, but there is no coverage: the log says `Unable to find a datacollector` and the build passes |
| `nuget.config` in the project directory | Packages come from another feed than nuget.org | NuGet uses nuget.org |

**A `.slnx` file does not count.** Newer SDKs create one by default, so ask for the old format:

```bash
dotnet new sln --name Svc --format sln
dotnet sln Svc.sln add App/App.csproj App.Tests/App.Tests.csproj
```

Only the project directory is mounted in the container, so files above it, such as a `Directory.Build.props` or `nuget.config` in the repository root, have no effect.

> **Renamed in 1.8.0.** `build-config.yaml` was called `project-build-config.yaml` before Golem 1.8.0. The old name is not read; a project that has only the old file fails with a message asking to rename it. If you pin the build image with `--build-image`, use a `build-dotnet` image of 1.8.0 or newer.

## A minimal project

```
projects/svc/
├── Svc.sln
├── build-config.yaml
├── App/
│   ├── App.csproj
│   ├── Greeter.cs
│   └── Program.cs
└── App.Tests/
    ├── App.Tests.csproj
    └── GreeterTests.cs
```

Create `Svc.sln` with the two commands above, once the projects exist.

`build-config.yaml`:

```yaml
publish:
  - project: App/App.csproj
```

`App/App.csproj`:

```xml
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net10.0</TargetFramework>
  </PropertyGroup>
</Project>
```

`App/Greeter.cs`:

```csharp
namespace App;

public static class Greeter
{
    public static string Greeting() => "hello";
}
```

`App/Program.cs`:

```csharp
System.Console.WriteLine(App.Greeter.Greeting());
```

`App.Tests/App.Tests.csproj`:

```xml
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net10.0</TargetFramework>
  </PropertyGroup>
  <ItemGroup>
    <PackageReference Include="Microsoft.NET.Test.Sdk" Version="18.13.0" />
    <PackageReference Include="MSTest.TestAdapter" Version="4.5.3" />
    <PackageReference Include="MSTest.TestFramework" Version="4.5.3" />
    <PackageReference Include="coverlet.collector" Version="10.1.1" />
    <ProjectReference Include="../App/App.csproj" />
  </ItemGroup>
</Project>
```

`App.Tests/GreeterTests.cs`:

```csharp
using Microsoft.VisualStudio.TestTools.UnitTesting;

namespace App.Tests;

[TestClass]
public class GreeterTests
{
    [TestMethod]
    [TestCategory("UnitTest")]
    public void Greets() => Assert.AreEqual("hello", Greeter.Greeting());
}
```

`gol build dotnet svc` then runs one test and writes the program to `artifacts/projects/svc/app/`.

## What the build does

The steps run in this order, all in the `Release` configuration, and the first failure stops the build:

1. `dotnet build` on the solution.
2. `dotnet test` on the solution, unless `--skip-validation` is given.
3. The commands determined by the `build-config.yaml` file in the project directory:
   - `publish` entries → runs `dotnet publish`
   - `pack` entries → runs `dotnet pack`
   - both → runs both `publish` and `pack`
4. The `extraCommands` of that file.

The repository's version is passed as `VersionPrefix`. A project that sets `<Version>` itself keeps its own version.

The image has only the newest SDK, .NET 11 now. Projects for an older target framework still build, and their tests run on the newer runtime. NuGet packages are not kept between builds, so each build downloads them again.

## The build configuration file

`build-config.yaml` has four fields, and needs at least one `publish` or `pack` entry:

| Field | Meaning |
|-------|---------|
| `publish[].project` | Path of a `.csproj` to publish, relative to the project directory |
| `publish[].extraArgs` | Extra arguments for that `dotnet publish`, as one string. It is split like a shell does, quotes included, but `$VAR` and `$(...)` are not expanded |
| `pack[].project` | Path of a `.csproj` to pack. An `extraArgs` here is ignored |
| `testCategories` | The [test categories](#test-categories) to run. Default: `UnitTest` |
| `extraCommands` | Commands run by `bash` in the project directory after everything else, with the version in `$VERSION`. One that fails stops the build |

```yaml
testCategories:
  - UnitTest
  - Integration
publish:
  - project: App/App.csproj
    extraArgs: '-r linux-x64 "/p:Description=two words"'
pack:
  - project: Lib/Lib.csproj
extraCommands:
  - echo "$VERSION" > artifacts/version.txt
```

## Test categories

Golem runs only the tests whose `TestCategory` is in `testCategories`, or is `UnitTest` when that list is not set. If no test matches, the log says `No test matches the given testcase filter` and the build passes, so check the number of tests in the log once.

How to give a test its category depends on the framework:

| Framework | Attribute |
|-----------|-----------|
| MSTest | `[TestCategory("UnitTest")]` |
| NUnit | `[Category("UnitTest")]` |
| xUnit | `[Trait("TestCategory", "UnitTest")]`. The common `[Trait("Category", "UnitTest")]` does **not** match |

A `testCategories` list replaces the default, so name `UnitTest` in it to keep those tests.

## What the build changes in your project

- **`bin/` and `obj/`** are written in each .NET project, as by a build on the host.
- **`artifacts/`** gets the output. Golem does not empty it, so test results and packages of earlier builds stay and are copied to the output again. Delete the folder when you want only the newest.
- Golem does not change your source and project files. Your own `extraCommands` can.

Add to `.gitignore`:

```
artifacts/
bin/
obj/
```

## Output

Golem copies everything in the project's `artifacts/` to `artifacts/projects/<name>/`, or the directory given with `--artifact-dir`:

| Path | Content |
|------|---------|
| `<project>/` | Published files. The folder is the name of the `.csproj` in lower case, with `.` turned into `_`: `My.App.csproj` gives `my_app/` |
| `nupkg/<Project>/` | Packages. Here `.` becomes `_` too, but upper case stays: `My.Lib.csproj` gives `nupkg/My_Lib/` |
| `tests/` | Test results (`.trx`) and coverage (`coverage.opencover.xml`) |

Two `publish` entries whose `.csproj` files have the same name write to the same folder.

## Passing `--env`

`--env KEY=VALUE` (repeatable) forwards an extra environment variable to the build container as `-e KEY=VALUE`, applied after Golem's own `-e` flags so a caller-supplied value wins. Repeat the flag for each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits `KEY` from the host environment.

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the .NET project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for artifact output (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for builds |
| `--pull-policy` / `--pull` | string | `always` | Docker pull policy for the build image (`always`, `missing`, `never`) |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) skips the `test` step. `extraCommands` still run.

## Examples

```bash
gol build dotnet myapp
gol build dotnet myapp --skip-validation
gol build dotnet --project-dir ./projects/myapp --project-name myapp
gol build dotnet myapp --env NUGET_XMLDOC_MODE=skip

gol build dotnet myapp --env NUGET_XMLDOC_MODE=skip -- --no-restore
```

### Build a .NET Executable

```bash
gol build dotnet myapp
```

### Build a .NET Library (Pack Instead of Publish)

Ensure your `build-config.yaml` has a `pack` entry:

```bash
gol build dotnet mylib
```

### Build .NET Without Tests

```bash
gol build dotnet myapp --skip-validation
```
