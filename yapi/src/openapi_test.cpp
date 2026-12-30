#include <openapi.hpp>

#include <filesystem>
#include <fstream>

#include <userver/formats/json/serialize.hpp>
#include <userver/utest/utest.hpp>

namespace {

using userver::formats::json::FromString;

UTEST(OpenApi, IndexNamesEveryDocument) {
    const auto dir = std::filesystem::temp_directory_path() / "yapi-openapi-test";
    std::filesystem::remove_all(dir);
    std::filesystem::create_directories(dir / "v3");
    std::ofstream(dir / "v3/api__v1_openapi.json") << "{}";
    std::ofstream(dir / "v3/apis__apps__v1_openapi.json") << "{}";
    std::ofstream(dir / "v3/README.md") << "not a document";

    const auto& registry = yapi::Registry::Builtin();
    const yapi::openapi::Documents docs(dir.string());
    const auto paths = FromString(docs.V3Index(registry))["paths"];
    EXPECT_EQ(paths.GetSize(), 2);
    for (const std::string key : {"api/v1", "apis/apps/v1"}) {
        const auto url = paths[key]["serverRelativeURL"].As<std::string>("");
        EXPECT_TRUE(url.starts_with("/openapi/v3/" + key + "?hash=")) << url;
        EXPECT_TRUE(docs.V3(registry, key));
    }
    std::filesystem::remove_all(dir);
}

UTEST(OpenApi, IndexWithoutDocumentsIsEmpty) {
    const yapi::openapi::Documents docs("/nowhere");
    EXPECT_EQ(FromString(docs.V3Index(yapi::Registry::Builtin()))["paths"].GetSize(), 0);
}

}  // namespace
