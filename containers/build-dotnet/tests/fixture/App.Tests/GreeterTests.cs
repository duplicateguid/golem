using Microsoft.VisualStudio.TestTools.UnitTesting;

namespace Smoke.Tests;

[TestClass]
public class GreeterTests
{
    [TestMethod]
    [TestCategory("UnitTest")]
    public void Greets() => Assert.AreEqual("app", Smoke.Lib.Greeter.Greeting());

    // The smoke test sets SMOKE_FAIL to check that a failing test fails the build.
    [TestMethod]
    [TestCategory("SmokeTest")]
    public void FailsOnRequest() =>
        Assert.IsNull(System.Environment.GetEnvironmentVariable("SMOKE_FAIL"));
}
