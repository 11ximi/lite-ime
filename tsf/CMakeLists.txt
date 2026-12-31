cmake_minimum_required(VERSION 3.20)
project(LiteImeTSF LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

add_library(LiteImeTSF SHARED
    dllmain.cpp
    tsf_tip.cpp
    ipc_client.cpp
    inproc_popup.cpp
    candidate_list.cpp
    LiteImeTSF.def
)

# Output arch-specific DLL name: LiteImeTSF64.dll (x64) / LiteImeTSF32.dll (x86)
if(CMAKE_SIZEOF_VOID_P EQUAL 8)
    set_target_properties(LiteImeTSF PROPERTIES OUTPUT_NAME "LiteImeTSF64")
else()
    set_target_properties(LiteImeTSF PROPERTIES OUTPUT_NAME "LiteImeTSF32")
endif()

target_compile_definitions(LiteImeTSF PRIVATE UNICODE _UNICODE WIN32_LEAN_AND_MEAN NOMINMAX)
target_link_libraries(LiteImeTSF PRIVATE ole32 oleaut32 advapi32 user32 gdi32 kernel32)

# Static CRT (/MT) so the TSF DLL has ZERO external MSVC runtime DLL dependencies in any host process!
if(MSVC)
    set_property(TARGET LiteImeTSF PROPERTY MSVC_RUNTIME_LIBRARY "MultiThreaded$<$<CONFIG:Debug>:Debug>")
    target_compile_options(LiteImeTSF PRIVATE /W4 /O2)
endif()
